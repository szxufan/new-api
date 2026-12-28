package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestSetupContextForTokenReturnXServedByRequiresAdmin(t *testing.T) {
	gin.SetMode(gin.TestMode)

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	origDB := model.DB
	model.DB = db
	t.Cleanup(func() { model.DB = origDB })

	require.NoError(t, db.AutoMigrate(&model.User{}, &model.Token{}))
	require.NoError(t, db.Create(&model.User{
		Id:       1,
		Username: "admin",
		Role:     common.RoleAdminUser,
		Status:   common.UserStatusEnabled,
		AffCode:  "admin-aff",
	}).Error)
	require.NoError(t, db.Create(&model.User{
		Id:       2,
		Username: "user",
		Role:     common.RoleCommonUser,
		Status:   common.UserStatusEnabled,
		AffCode:  "user-aff",
	}).Error)

	tests := []struct {
		name  string
		token *model.Token
		want  bool
	}{
		{
			name:  "admin token enabled",
			token: &model.Token{UserId: 1, ReturnXServedBy: true},
			want:  true,
		},
		{
			name:  "admin token disabled",
			token: &model.Token{UserId: 1, ReturnXServedBy: false},
			want:  false,
		},
		{
			name:  "normal user token enabled",
			token: &model.Token{UserId: 2, ReturnXServedBy: true},
			want:  false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
			ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
			require.NoError(t, SetupContextForToken(ctx, tt.token))
			require.Equal(t, tt.want, common.GetContextKeyBool(ctx, constant.ContextKeyTokenReturnXServedBy))
		})
	}
}
