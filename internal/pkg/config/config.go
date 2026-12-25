// Package config は、環境変数から設定を読む。
//
// 環境変数がないときの既定の値（"A" "B" "C" や "pass"）は、手元で試すためのもの。
// 外から届く所で動かすときは、かならず環境変数で自分の値を渡す。
package config

import (
	"fmt"
	"os"

	"github.com/go-sql-driver/mysql"
)

// getEnv は環境変数を読み、なければ defaultValue を返す。
func getEnv(key, defaultValue string) string {
	if value, exists := os.LookupEnv(key); exists {
		return value
	}
	return defaultValue
}

// GetSecretKey は昔の入口（v1）のための鍵。いまのコードからは呼ばれていない。
func GetSecretKey() string {
	return getEnv("SECRET_KEY", "A")
}

// GetSecretKeySaveV2 は、セーブを送るときの署名の鍵（環境変数 SAVE）。
// 名前は V2 だが、v4 の入口でも同じ鍵を使う。
func GetSecretKeySaveV2() string {
	return getEnv("SAVE", "B")
}

// GetSecretKeyLoadV2 は、読むときの署名と、返すセーブに付ける署名の鍵（環境変数 LOAD）。
// セーブ用と分けてあるので、片方が漏れても、もう片方の署名は作れない。
func GetSecretKeyLoadV2() string {
	return getEnv("LOAD", "C")
}

// GetSignatureBypassToken は、署名の確かめを通り抜けるための合言葉。
// 空（既定）なら、通り抜けはできない。
func GetSignatureBypassToken() string {
	return getEnv("SIGNATURE_BYPASS_TOKEN", "")
}

// AppAddr は、サーバーが待ち受ける場所（例 ":8080"）。
func AppAddr() string {
	return getEnv("APP_ADDR", ":8080")
}

// MySQL は DB へのつなぎ方を組み立てる。
// 環境変数 NS_MARIADB_PORT があれば NS_MARIADB_* を、なければ DB_* を読む。
func MySQL() *mysql.Config {
	c := mysql.NewConfig()

	_, isDeployedOnNeoShowcase := os.LookupEnv("NS_MARIADB_PORT")
	if isDeployedOnNeoShowcase {
		c.User = getEnv("NS_MARIADB_USER", "root")
		c.Passwd = getEnv("NS_MARIADB_PASSWORD", "pass")
		c.Net = getEnv("DB_NET", "tcp")
		c.Addr = fmt.Sprintf(
			"%s:%s",
			getEnv("NS_MARIADB_HOSTNAME", "localhost"),
			getEnv("NS_MARIADB_PORT", "3306"),
		)
		c.DBName = getEnv("NS_MARIADB_DATABASE", "app")
	} else {
		c.User = getEnv("DB_USER", "root")
		c.Passwd = getEnv("DB_PASSWORD", "pass")
		c.Net = getEnv("DB_NET", "tcp")
		c.Addr = fmt.Sprintf(
			"%s:%s",
			getEnv("DB_HOST", "localhost"),
			getEnv("DB_PORT", "3306"),
		)
		c.DBName = getEnv("DB_NAME", "app")
	}
	c.Collation = "utf8mb4_general_ci"
	c.AllowNativePasswords = true
	// DB の日時を Go の time.Time として受け取る。
	c.ParseTime = true

	return c
}
