package servicetest

import (
	"context"
	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

// createLocalUser 直建本地口令账号（绕开邀请码注册闸门——闸门语义有自己的用例覆盖）。
func CreateLocalUser(ctx context.Context, db *gorm.DB, username string) error {
	hash, err := bcrypt.GenerateFromPassword([]byte("pass-123456"), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	return repo.CreateUser(ctx, db, &model.User{Username: username, PwdHash: string(hash),
		Role: bianqueauth.RoleUser, CreatedAt: time.Now()})
}
