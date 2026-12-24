package model

import (
	"fmt"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	perfMetricPurgeGlobalScope = 0
	perfMetricPurgeModelScope  = 1
)

// PerfMetricPurgeState is shared by every node. Hot buckets carry the token
// from which they were created and may only be flushed while it stays current.
type PerfMetricPurgeState struct {
	Id         int    `gorm:"primaryKey"`
	Scope      int    `gorm:"uniqueIndex:idx_perf_purge_scope_model,priority:1"`
	ModelName  string `gorm:"size:128;uniqueIndex:idx_perf_purge_scope_model,priority:2"`
	Generation uint64 `gorm:"not null;default:0"`
}

type PerfMetricPurgeToken struct {
	Global uint64
	Model  uint64
}

type PerfMetricPurgeSnapshot struct {
	Global uint64
	Models map[string]uint64
}

func ensurePerfMetricPurgeStates(modelName string, all bool) error {
	states := []PerfMetricPurgeState{{Scope: perfMetricPurgeGlobalScope}}
	if !all {
		states = append(states, PerfMetricPurgeState{
			Scope:     perfMetricPurgeModelScope,
			ModelName: modelName,
		})
	}
	return DB.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "scope"}, {Name: "model_name"}},
		DoNothing: true,
	}).Create(&states).Error
}

func perfMetricPurgeStateFilter(modelName string, all bool) (string, []interface{}) {
	if all {
		return "scope = ?", []interface{}{perfMetricPurgeGlobalScope}
	}
	return "(scope = ? AND model_name = '') OR (scope = ? AND model_name = ?)", []interface{}{
		perfMetricPurgeGlobalScope, perfMetricPurgeModelScope, modelName,
	}
}

func lockPerfMetricPurgeStates(tx *gorm.DB, modelName string, all bool) error {
	where, args := perfMetricPurgeStateFilter(modelName, all)
	// A no-op UPDATE takes the database's row/write locks on every supported
	// database. Unlike SELECT ... FOR UPDATE it also works on SQLite.
	return tx.Model(&PerfMetricPurgeState{}).Where(where, args...).
		Update("generation", gorm.Expr("generation")).Error
}

func getPerfMetricPurgeToken(tx *gorm.DB, modelName string) (PerfMetricPurgeToken, error) {
	var states []PerfMetricPurgeState
	err := tx.Where("scope = ? OR (scope = ? AND model_name = ?)",
		perfMetricPurgeGlobalScope, perfMetricPurgeModelScope, modelName).Find(&states).Error
	if err != nil {
		return PerfMetricPurgeToken{}, err
	}
	var token PerfMetricPurgeToken
	for _, state := range states {
		if state.Scope == perfMetricPurgeGlobalScope {
			token.Global = state.Generation
		} else {
			token.Model = state.Generation
		}
	}
	return token, nil
}

func GetPerfMetricPurgeToken(modelName string) (PerfMetricPurgeToken, error) {
	return getPerfMetricPurgeToken(DB, modelName)
}

func GetPerfMetricPurgeSnapshot() (PerfMetricPurgeSnapshot, error) {
	var states []PerfMetricPurgeState
	if err := DB.Find(&states).Error; err != nil {
		return PerfMetricPurgeSnapshot{}, err
	}
	snapshot := PerfMetricPurgeSnapshot{Models: make(map[string]uint64)}
	for _, state := range states {
		if state.Scope == perfMetricPurgeGlobalScope {
			snapshot.Global = state.Generation
		} else if state.Scope == perfMetricPurgeModelScope {
			snapshot.Models[state.ModelName] = state.Generation
		}
	}
	return snapshot, nil
}

// PurgePerfMetrics increments the shared generation and deletes persisted
// rows atomically. Flushes on other nodes lock the same generation rows, so
// they either commit before this delete or observe the new generation and
// discard their stale buckets.
func PurgePerfMetrics(modelName string, all bool) (int64, PerfMetricPurgeToken, error) {
	if !all && modelName == "" {
		return 0, PerfMetricPurgeToken{}, fmt.Errorf("model is required")
	}
	if err := ensurePerfMetricPurgeStates(modelName, all); err != nil {
		return 0, PerfMetricPurgeToken{}, err
	}

	tx := DB.Begin()
	if tx.Error != nil {
		return 0, PerfMetricPurgeToken{}, tx.Error
	}
	defer tx.Rollback()
	if err := lockPerfMetricPurgeStates(tx, modelName, all); err != nil {
		return 0, PerfMetricPurgeToken{}, err
	}

	stateScope := perfMetricPurgeModelScope
	stateModel := modelName
	if all {
		stateScope = perfMetricPurgeGlobalScope
		stateModel = ""
	}
	if err := tx.Model(&PerfMetricPurgeState{}).
		Where("scope = ? AND model_name = ?", stateScope, stateModel).
		Update("generation", gorm.Expr("generation + 1")).Error; err != nil {
		return 0, PerfMetricPurgeToken{}, err
	}

	var result *gorm.DB
	if all {
		result = tx.Where("1 = 1").Delete(&PerfMetric{})
	} else {
		result = tx.Where("model_name = ?", modelName).Delete(&PerfMetric{})
	}
	if result.Error != nil {
		return 0, PerfMetricPurgeToken{}, result.Error
	}
	token, err := getPerfMetricPurgeToken(tx, modelName)
	if err != nil {
		return 0, PerfMetricPurgeToken{}, err
	}
	if err = tx.Commit().Error; err != nil {
		return 0, PerfMetricPurgeToken{}, err
	}
	return result.RowsAffected, token, nil
}

// UpsertPerfMetricIfCurrent writes a bucket only if its purge token is still
// current. The generation rows remain locked until the upsert commits, making
// this safe against a concurrent purge on any node sharing the database.
func UpsertPerfMetricIfCurrent(metric *PerfMetric, expected PerfMetricPurgeToken) (bool, error) {
	if metric == nil || metric.RequestCount == 0 {
		return true, nil
	}
	if err := ensurePerfMetricPurgeStates(metric.ModelName, false); err != nil {
		return false, err
	}

	tx := DB.Begin()
	if tx.Error != nil {
		return false, tx.Error
	}
	defer tx.Rollback()
	if err := lockPerfMetricPurgeStates(tx, metric.ModelName, false); err != nil {
		return false, err
	}
	current, err := getPerfMetricPurgeToken(tx, metric.ModelName)
	if err != nil {
		return false, err
	}
	if current != expected {
		return false, nil
	}
	if err = upsertPerfMetric(tx, metric); err != nil {
		return false, err
	}
	if err = tx.Commit().Error; err != nil {
		return false, err
	}
	return true, nil
}
