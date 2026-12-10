package main

import (
	"database/sql"
	"errors"
	"net/http"
	"net/mail"
	"strings"

	"github.com/go-sql-driver/mysql"
	"golang.org/x/crypto/bcrypt"
)

func (a *app) loginPage(w http.ResponseWriter, r *http.Request) {
	switch viewer(r).Role {
	case "store":
		redirect(w, r, "/toko")
	case "renter":
		redirect(w, r, "/")
	default:
		a.render(w, r, "account", "Masuk", false)
	}
}
func (a *app) registerPage(w http.ResponseWriter, r *http.Request) {
	if viewer(r).ID != 0 {
		redirect(w, r, "/")
		return
	}
	a.render(w, r, "account", "Daftar penyewa", true)
}
func (a *app) register(w http.ResponseWriter, r *http.Request) {
	if viewer(r).ID != 0 {
		redirect(w, r, "/")
		return
	}
	name, email, password := field(r, "name"), strings.ToLower(field(r, "email")), r.PostFormValue("password")
	parsed, err := mail.ParseAddress(email)
	if err != nil || parsed.Address != email || len(email) > 190 || len(name) < 2 || len(name) > 100 || len(password) < 8 || len(password) > 72 {
		a.writePage(w, r, 422, "account", "Daftar penyewa", "Isi nama, email yang valid, dan kata sandi 8–72 byte.", true)
		return
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	result, err := a.db.ExecContext(r.Context(), "INSERT INTO users(name,email,password_hash,role) VALUES (?,?,?,'renter')", name, email, hash)
	var dbErr *mysql.MySQLError
	if errors.As(err, &dbErr) && dbErr.Number == 1062 {
		a.writePage(w, r, 422, "account", "Daftar penyewa", "Alamat email sudah terdaftar.", true)
		return
	}
	if err != nil {
		a.fail(w, r, err)
		return
	}
	id, err := result.LastInsertId()
	if err != nil {
		a.fail(w, r, err)
		return
	}
	a.startSession(w, r, id, "renter")
}
func (a *app) login(w http.ResponseWriter, r *http.Request) {
	if viewer(r).ID != 0 {
		a.loginPage(w, r)
		return
	}
	var id int64
	var role, hash string
	err := a.db.QueryRowContext(r.Context(), "SELECT id,role,password_hash FROM users WHERE email=?", strings.ToLower(field(r, "email"))).Scan(&id, &role, &hash)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		a.fail(w, r, err)
		return
	}
	if err != nil || bcrypt.CompareHashAndPassword([]byte(hash), []byte(r.PostFormValue("password"))) != nil {
		a.writePage(w, r, 422, "account", "Masuk", "Email atau kata sandi keliru.", false)
		return
	}
	a.startSession(w, r, id, role)
}
func (a *app) startSession(w http.ResponseWriter, r *http.Request, id int64, role string) {
	token := randomToken()
	if _, err := a.db.ExecContext(r.Context(), "INSERT INTO sessions(token_hash,user_id,expires_at) VALUES (?,?,UTC_TIMESTAMP()+INTERVAL 1 DAY)", digest(token), id); err != nil {
		a.fail(w, r, err)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: "ms_session", Value: token, Path: "/", MaxAge: 86400, HttpOnly: true, Secure: r.TLS != nil, SameSite: http.SameSiteLaxMode})
	if role == "store" {
		redirect(w, r, "/toko")
		return
	}
	redirect(w, r, "/")
}
func (a *app) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie("ms_session"); err == nil {
		if _, err := a.db.ExecContext(r.Context(), "DELETE FROM sessions WHERE token_hash=?", digest(c.Value)); err != nil {
			a.fail(w, r, err)
			return
		}
	}
	http.SetCookie(w, &http.Cookie{Name: "ms_session", Path: "/", MaxAge: -1, HttpOnly: true, Secure: r.TLS != nil, SameSite: http.SameSiteLaxMode})
	redirect(w, r, "/")
}
