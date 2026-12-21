package models

import (
	"net/mail"
	"strings"
	"time"
	"unicode/utf8"
)

type User struct {
	ID    int    `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
}

func (u User) Valid() bool {
	if u.Name == "" || utf8.RuneCountInString(u.Name) > 100 || len(u.Email) > 254 || strings.ContainsAny(u.Email, "\r\n") {
		return false
	}
	address, err := mail.ParseAddress(u.Email)
	return err == nil && address.Address == u.Email
}

type Notification struct {
	ID        string    `json:"event_id"`
	Action    string    `json:"action"`
	UserID    int       `json:"user_id"`
	CreatedAt time.Time `json:"created_at"`
}
