package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"
)

//go:embed schema.sql web
var assets embed.FS

const dateFormat = "2006-01-02"
const maxBody = 6 << 20

var wita = time.FixedZone("WITA", 8*60*60)
var categories = []string{"Boko", "Pasangan", "Bayu Pokko", "Pasangan Rawang", "Lipa’", "Lipa’ Diratte"}
var occasions = []string{"Wisuda", "Pernikahan", "Pentas Budaya", "Acara Resmi"}
var regions = []string{"Polewali Mandar", "Majene"}
var sizes = []string{"S", "M", "L", "XL", "Semua Ukuran"}

type app struct {
	db    *sql.DB
	pages *template.Template
}

type user struct {
	ID, StoreID int64
	Name, Role  string
}

type sessionKey struct{}

type page struct {
	Title, CSRF, Message, Today string
	User                        user
	Data                        any
}

type validationError string

func (e validationError) Error() string { return string(e) }

func main() {
	cfg := mysql.NewConfig()
	cfg.User = env("DB_USER", "root")
	cfg.Passwd = os.Getenv("DB_PASSWORD")
	cfg.Net = "tcp"
	cfg.Addr = env("DB_HOST", "127.0.0.1") + ":" + env("DB_PORT", "3306")
	cfg.DBName = env("DB_NAME", "mandarstyle")
	cfg.ParseTime = true
	cfg.Timeout = 5 * time.Second
	db, err := sql.Open("mysql", cfg.FormatDSN())
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(12)
	db.SetMaxIdleConns(6)
	if err := db.Ping(); err != nil {
		log.Fatalf("MySQL belum terhubung. Cek Laragon, database, dan variabel DB_*. %v", err)
	}
	if err := initSchema(db); err != nil {
		log.Fatalf("Skema database: %v", err)
	}
	if os.Getenv("DEMO_SEED") == "1" {
		if err := seed(db); err != nil {
			log.Fatalf("Data demo: %v", err)
		}
	}
	funcs := template.FuncMap{
		"rp": rupiah, "label": statusLabel, "next": nextStatus, "date": func(d time.Time) string { return d.Format("02/01/2006") },
		"code": func(id int64) string { return fmt.Sprintf("MS-%06d", id) },
		"sub":  func(a, b int64) int64 { return a - b }, "dict": makeDict,
	}
	pages, err := template.New("pages").Funcs(funcs).ParseFS(assets, "web/templates/*.html")
	if err != nil {
		log.Fatal(err)
	}
	a := &app{db: db, pages: pages}
	addr := env("APP_ADDR", "127.0.0.1:8080")
	server := &http.Server{Addr: addr, Handler: a.routes(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 20 * time.Second, WriteTimeout: 25 * time.Second, IdleTimeout: 60 * time.Second}
	log.Printf("MandarStyle aktif di http://%s", addr)
	log.Fatal(server.ListenAndServe())
}

func (a *app) routes() http.Handler {
	mux := http.NewServeMux()
	static, err := fs.Sub(assets, "web/static")
	if err != nil {
		panic(err)
	}
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServer(http.FS(static))))
	mux.HandleFunc("GET /{$}", a.catalog)
	mux.HandleFunc("GET /busana/{id}", a.productDetail)
	mux.HandleFunc("GET /foto/{id}", a.photo)
	mux.HandleFunc("GET /masuk", a.loginPage)
	mux.HandleFunc("POST /masuk", a.login)
	mux.HandleFunc("GET /daftar", a.registerPage)
	mux.HandleFunc("POST /daftar", a.register)
	mux.HandleFunc("POST /keluar", a.logout)
	mux.HandleFunc("GET /keranjang", a.role("renter", a.cart))
	mux.HandleFunc("POST /keranjang/tambah", a.role("renter", a.addCart))
	mux.HandleFunc("POST /keranjang/{id}", a.role("renter", a.changeCart))
	mux.HandleFunc("GET /checkout", a.role("renter", a.checkoutPage))
	mux.HandleFunc("POST /checkout", a.role("renter", a.checkout))
	mux.HandleFunc("GET /pesanan", a.role("renter", a.myOrders))
	mux.HandleFunc("GET /pesanan/{id}", a.role("renter", a.orderDetail))
	mux.HandleFunc("POST /pesanan/{id}/lunasi", a.role("renter", a.settle))
	mux.HandleFunc("GET /toko", a.role("store", a.dashboard))
	mux.HandleFunc("GET /toko/busana", a.role("store", a.storeProducts))
	mux.HandleFunc("GET /toko/busana/baru", a.role("store", a.editProduct))
	mux.HandleFunc("POST /toko/busana/baru", a.role("store", a.saveProduct))
	mux.HandleFunc("GET /toko/busana/{id}", a.role("store", a.editProduct))
	mux.HandleFunc("POST /toko/busana/{id}", a.role("store", a.saveProduct))
	mux.HandleFunc("GET /toko/kalender", a.role("store", a.calendar))
	mux.HandleFunc("GET /toko/pesanan", a.role("store", a.storeOrders))
	mux.HandleFunc("GET /toko/pesanan/{id}", a.role("store", a.orderDetail))
	mux.HandleFunc("POST /toko/pesanan/{id}", a.role("store", a.updateStatus))
	mux.HandleFunc("GET /toko/profil", a.role("store", a.profile))
	mux.HandleFunc("POST /toko/profil", a.role("store", a.saveProfile))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self'; style-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'")
		if !strings.HasPrefix(r.URL.Path, "/static/") {
			w.Header().Set("Cache-Control", "no-store")
		}
		csrf, err := r.Cookie("ms_csrf")
		if err != nil {
			csrf = &http.Cookie{Name: "ms_csrf", Value: randomToken(), Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: r.TLS != nil}
			http.SetCookie(w, csrf)
			r.AddCookie(csrf)
		}
		if r.Method == http.MethodPost {
			r.Body = http.MaxBytesReader(w, r.Body, maxBody)
			if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
				err = r.ParseMultipartForm(maxBody)
				if r.MultipartForm != nil {
					defer r.MultipartForm.RemoveAll()
				}
			} else {
				err = r.ParseForm()
			}
			if err != nil {
				a.fail(w, r, validationError("Formulir tidak valid atau terlalu besar."))
				return
			}
			if r.PostFormValue("csrf") != csrf.Value {
				http.Error(w, "Sesi formulir kedaluwarsa. Muat ulang halaman.", http.StatusForbidden)
				return
			}
		}
		var u user
		if cookie, err := r.Cookie("ms_session"); err == nil {
			err = a.db.QueryRowContext(r.Context(), `SELECT u.id,u.name,u.role,COALESCE(u.store_id,0) FROM sessions s JOIN users u ON u.id=s.user_id WHERE s.token_hash=? AND s.expires_at>UTC_TIMESTAMP()`, digest(cookie.Value)).Scan(&u.ID, &u.Name, &u.Role, &u.StoreID)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				a.fail(w, r, err)
				return
			}
		}
		mux.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), sessionKey{}, u)))
	})
}

func (a *app) role(role string, handler http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u := viewer(r)
		if u.ID == 0 {
			redirect(w, r, "/masuk")
			return
		}
		if u.Role != role {
			http.Error(w, "Halaman ini khusus akun "+map[string]string{"renter": "penyewa", "store": "toko"}[role]+".", http.StatusForbidden)
			return
		}
		handler(w, r)
	}
}

func (a *app) render(w http.ResponseWriter, r *http.Request, name, title string, data any) {
	a.writePage(w, r, http.StatusOK, name, title, "", data)
}

func (a *app) writePage(w http.ResponseWriter, r *http.Request, code int, name, title, message string, data any) {
	csrf, _ := r.Cookie("ms_csrf")
	p := page{Title: title, User: viewer(r), Data: data, Message: message, Today: today().Format(dateFormat)}
	if csrf != nil {
		p.CSRF = csrf.Value
	}
	var out bytes.Buffer
	if err := a.pages.ExecuteTemplate(&out, name, p); err != nil {
		log.Printf("Template %s: %v", name, err)
		http.Error(w, "Halaman belum bisa ditampilkan.", 500)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(code)
	if _, err := io.Copy(w, &out); err != nil {
		log.Print(err)
	}
}

func (a *app) fail(w http.ResponseWriter, r *http.Request, err error) {
	var validation validationError
	switch {
	case errors.As(err, &validation):
		a.writePage(w, r, 422, "error", "Periksa kembali", validation.Error(), nil)
	case errors.Is(err, sql.ErrNoRows):
		a.writePage(w, r, 404, "error", "Halaman tidak ditemukan", "Data yang kamu cari tidak tersedia.", nil)
	default:
		log.Printf("%s %s: %v", r.Method, r.URL.Path, err)
		a.writePage(w, r, 500, "error", "Terjadi kendala", "Coba kembali beberapa saat lagi.", nil)
	}
}

func initSchema(db *sql.DB) error {
	raw, err := assets.ReadFile("schema.sql")
	if err != nil {
		return err
	}
	for _, stmt := range strings.Split(string(raw), ";") {
		if stmt = strings.TrimSpace(stmt); stmt != "" {
			if _, err := db.Exec(stmt); err != nil {
				return err
			}
		}
	}
	return nil
}

func env(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}
func viewer(r *http.Request) user {
	u, _ := r.Context().Value(sessionKey{}).(user)
	return u
}
func idFrom(r *http.Request) int64              { id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64); return id }
func field(r *http.Request, name string) string { return strings.TrimSpace(r.PostFormValue(name)) }
func number(s string) int64                     { n, _ := strconv.ParseInt(s, 10, 64); return n }
func randomToken() string {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b[:])
}
func digest(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }
func redirect(w http.ResponseWriter, r *http.Request, path string) {
	http.Redirect(w, r, path, http.StatusSeeOther)
}
func today() time.Time {
	d, _ := time.Parse(dateFormat, time.Now().In(wita).Format(dateFormat))
	return d
}
func rupiah(n int64) string {
	s := strconv.FormatInt(n, 10)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "." + s[i:]
	}
	return "Rp" + s
}
func makeDict(args ...any) map[string]any {
	out := make(map[string]any, len(args)/2)
	for i := 0; i < len(args); i += 2 {
		out[args[i].(string)] = args[i+1]
	}
	return out
}
