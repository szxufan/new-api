package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// LOG_SQL_DSN 未设置时 LOG_DB 复用主库，LogSqlType 必须修正为与主库同引擎，
// 否则按其分支生成的 SQL（JSON 提取等）会被发到错误引擎（PG 报
// function json_valid(text) does not exist）。
func TestInitLogDBFallbackSyncsLogSqlType(t *testing.T) {
	oldPostgreSQL, oldMySQL, oldLogSqlType := common.UsingPostgreSQL, common.UsingMySQL, common.LogSqlType
	t.Cleanup(func() {
		common.UsingPostgreSQL, common.UsingMySQL, common.LogSqlType = oldPostgreSQL, oldMySQL, oldLogSqlType
	})
	t.Setenv("LOG_SQL_DSN", "")

	cases := []struct {
		name         string
		postgreSQL   bool
		mySQL        bool
		wantLogSqlTp string
	}{
		{"postgresql main db", true, false, common.DatabaseTypePostgreSQL},
		{"mysql main db", false, true, common.DatabaseTypeMySQL},
		{"sqlite main db", false, false, common.DatabaseTypeSQLite},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			common.UsingPostgreSQL = c.postgreSQL
			common.UsingMySQL = c.mySQL
			common.LogSqlType = common.DatabaseTypeSQLite // 模拟默认值失真

			require.NoError(t, InitLogDB())
			assert.Equal(t, c.wantLogSqlTp, common.LogSqlType)
			assert.Same(t, DB, LOG_DB)
		})
	}
}
