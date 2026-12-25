package repository

import (
	"github.com/jmoiron/sqlx"
)

// Repository は、DB とのやりとり（SQL）をまとめた型。
// handler は SQL を直接書かず、この型のメソッドを呼ぶ。
type Repository struct {
	db *sqlx.DB
}

func New(db *sqlx.DB) *Repository {
	return &Repository{db: db}
}
