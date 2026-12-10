package main

import (
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
)

type shop struct{ Name, Region, Address, Phone, Hours string }

func (a *app) dashboard(w http.ResponseWriter, r *http.Request) {
	list, err := readOrders(r.Context(), a.db, ` WHERE o.store_id=? AND o.status IN ('pending','confirmed','ready','rented') ORDER BY o.start_date,o.id`, viewer(r).StoreID)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	var pending, pickup, returns int
	now := today()
	for _, o := range list {
		if o.Status == "pending" {
			pending++
		}
		if o.Start.Equal(now) && (o.Status == "confirmed" || o.Status == "ready") {
			pickup++
		}
		if o.Status == "rented" && !o.End.After(now) {
			returns++
		}
	}
	a.render(w, r, "dashboard", "Dashboard toko", makeDict("Pending", pending, "Pickup", pickup, "Returns", returns, "Orders", list))
}
func (a *app) storeProducts(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	list, err := listProducts(ctx, a.db, " WHERE p.store_id=? ORDER BY p.id DESC", viewer(r).StoreID)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	for i := range list {
		list[i].Variants, err = listVariants(ctx, a.db, list[i].ID)
		if err != nil {
			a.fail(w, r, err)
			return
		}
	}
	a.render(w, r, "products", "Kelola busana", list)
}
func (a *app) editProduct(w http.ResponseWriter, r *http.Request) {
	p := product{Active: true}
	title := "Tambah busana"
	if r.PathValue("id") != "" {
		title = "Edit busana"
		var err error
		p, err = scanProduct(a.db.QueryRowContext(r.Context(), productSelect+" WHERE p.id=? AND p.store_id=?", idFrom(r), viewer(r).StoreID))
		if err != nil {
			a.fail(w, r, err)
			return
		}
		p.Variants, err = listVariants(r.Context(), a.db, p.ID)
		if err != nil {
			a.fail(w, r, err)
			return
		}
	}
	a.render(w, r, "edit", title, makeDict("Product", p, "Sizes", sizes, "Categories", categories, "Occasions", occasions))
}
func (a *app) saveProduct(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p := product{ID: idFrom(r), StoreID: viewer(r).StoreID, Name: field(r, "name"), Category: field(r, "category"), Occasion: field(r, "occasion"), Description: field(r, "description"), Contents: field(r, "contents"), Price: number(field(r, "price")), Active: field(r, "active") == "yes"}
	if len(p.Name) < 2 || len(p.Name) > 120 || !slices.Contains(categories, p.Category) || !slices.Contains(occasions, p.Occasion) || p.Price < 1 || p.Price > 100000000 || len(p.Description) < 3 || len(p.Description) > 2000 || len(p.Contents) < 2 || len(p.Contents) > 1200 {
		a.fail(w, r, validationError("Lengkapi nama, kategori, acara, isi paket, deskripsi, dan harga sewa yang valid."))
		return
	}
	newStocks := map[string]int{}
	for _, size := range sizes {
		value := field(r, "stock_"+size)
		if value == "" {
			continue
		}
		n := number(value)
		if (n == 0 && value != "0") || n < 0 || n > 100 {
			a.fail(w, r, validationError("Stok setiap ukuran harus antara 0–100 set."))
			return
		}
		newStocks[size] = int(n)
	}
	if len(newStocks) == 0 {
		a.fail(w, r, validationError("Isi stok minimal satu ukuran."))
		return
	}
	photo, err := readPhoto(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	tx, err := a.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		a.fail(w, r, err)
		return
	}
	defer tx.Rollback()
	if err := storeLock(ctx, tx, p.StoreID); err != nil {
		a.fail(w, r, err)
		return
	}
	if r.PathValue("id") == "" {
		result, err := tx.ExecContext(ctx, `INSERT INTO products(store_id,name,category,occasion,description,package_contents,price,active,photo) VALUES (?,?,?,?,?,?,?,?,?)`, p.StoreID, p.Name, p.Category, p.Occasion, p.Description, p.Contents, p.Price, p.Active, photo)
		if err != nil {
			a.fail(w, r, err)
			return
		}
		p.ID, err = result.LastInsertId()
		if err != nil {
			a.fail(w, r, err)
			return
		}
	} else {
		var found int64
		if err := tx.QueryRowContext(ctx, "SELECT id FROM products WHERE id=? AND store_id=?", p.ID, p.StoreID).Scan(&found); err != nil {
			a.fail(w, r, err)
			return
		}
		_, err := tx.ExecContext(ctx, `UPDATE products SET name=?,category=?,occasion=?,description=?,package_contents=?,price=?,active=?,photo=COALESCE(?,photo) WHERE id=? AND store_id=?`, p.Name, p.Category, p.Occasion, p.Description, p.Contents, p.Price, p.Active, photo, p.ID, p.StoreID)
		if err != nil {
			a.fail(w, r, err)
			return
		}
	}
	old, err := listVariants(ctx, tx, p.ID)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	for _, v := range old {
		current, exists := newStocks[v.Size]
		if !exists {
			newStocks[v.Size] = 0
		}
		if current >= v.Stock {
			continue
		}
		required, err := reservedPeak(tx, v.ID, r)
		if err != nil {
			a.fail(w, r, err)
			return
		}
		if current < required {
			a.fail(w, r, validationError(fmt.Sprintf("Ukuran %s masih membutuhkan minimal %d set untuk booking aktif.", v.Size, required)))
			return
		}
	}
	for _, size := range sizes {
		stock, exists := newStocks[size]
		if !exists {
			continue
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO variants(product_id,size,stock) VALUES (?,?,?) ON DUPLICATE KEY UPDATE stock=?`, p.ID, size, stock, stock)
		if err != nil {
			a.fail(w, r, err)
			return
		}
	}
	if err := tx.Commit(); err != nil {
		a.fail(w, r, err)
		return
	}
	redirect(w, r, "/toko/busana")
}
func readPhoto(r *http.Request) ([]byte, error) {
	file, _, err := r.FormFile("photo")
	if errors.Is(err, http.ErrMissingFile) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer file.Close()
	const capBytes = 4 << 20
	data, err := io.ReadAll(io.LimitReader(file, capBytes+1))
	if err != nil {
		return nil, err
	}
	kind := http.DetectContentType(data)
	if len(data) > capBytes || (kind != "image/jpeg" && kind != "image/png" && kind != "image/webp") {
		return nil, validationError("Foto harus JPG, PNG, atau WebP dengan ukuran maksimal 4 MB.")
	}
	return data, nil
}
func reservedPeak(tx *sql.Tx, id int64, r *http.Request) (int, error) {
	now := today()
	rows, err := tx.QueryContext(r.Context(), `SELECT o.start_date,o.end_date,i.qty,o.status FROM order_items i JOIN orders o ON o.id=i.order_id
  WHERE i.variant_id=? AND o.status IN ('pending','confirmed','ready','rented') AND (o.end_date>=? OR o.status='rented')`, id, now.Format(dateFormat))
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	totals := map[time.Time]int{}
	peak, overdue := 0, 0
	for rows.Next() {
		var start, end time.Time
		var qty int
		var status string
		if err := rows.Scan(&start, &end, &qty, &status); err != nil {
			return 0, err
		}
		if start.Before(now) {
			start = now
		}
		if status == "rented" && end.Before(now) {
			overdue += qty
			continue
		}
		for d := start; !d.After(end); d = d.AddDate(0, 0, 1) {
			totals[d] += qty
			peak = max(peak, totals[d])
		}
	}
	return peak + overdue, rows.Err()
}

func (a *app) calendar(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q := r.URL.Query()
	start, err := time.Parse(dateFormat, q.Get("mulai"))
	if err != nil {
		start = today()
	}
	if start.Before(today().AddDate(-1, 0, 0)) || start.After(today().AddDate(1, 0, 0)) {
		a.fail(w, r, validationError("Pilih tanggal kalender dalam rentang satu tahun dari hari ini."))
		return
	}
	end := start.AddDate(0, 0, 6)
	storeID := viewer(r).StoreID
	orders, err := readOrders(ctx, a.db, ` WHERE o.store_id=? AND o.status<>'cancelled' AND o.start_date<=? AND (o.end_date>=? OR o.status='rented') ORDER BY o.start_date,o.id`, storeID, end.Format(dateFormat), start.Format(dateFormat))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	products, err := listProducts(ctx, a.db, " WHERE p.store_id=? ORDER BY p.name", storeID)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	headers := make([]string, 7)
	for i := range headers {
		headers[i] = start.AddDate(0, 0, i).Format("02/01")
	}
	type calendarRow struct {
		Name, Size string
		Days       []calendarDay
	}
	var table []calendarRow
	for _, p := range products {
		if pid := number(q.Get("produk")); pid > 0 && p.ID != pid {
			continue
		}
		variants, err := listVariants(ctx, a.db, p.ID)
		if err != nil {
			a.fail(w, r, err)
			return
		}
		for _, v := range variants {
			days, _, err := availability(ctx, a.db, v, start, end)
			if err != nil {
				a.fail(w, r, err)
				return
			}
			table = append(table, calendarRow{p.Name, v.Size, days})
		}
	}
	a.render(w, r, "calendar", "Kalender sewa", makeDict("Orders", orders, "Rows", table, "Headers", headers, "Start", start.Format(dateFormat), "End", end, "Products", products, "Selected", number(q.Get("produk"))))
}

func (a *app) profile(w http.ResponseWriter, r *http.Request) {
	var p shop
	err := a.db.QueryRowContext(r.Context(), "SELECT name,region,address,phone,hours FROM stores WHERE id=?", viewer(r).StoreID).Scan(&p.Name, &p.Region, &p.Address, &p.Phone, &p.Hours)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	a.render(w, r, "profile", "Profil toko", makeDict("Shop", p, "Regions", regions, "Saved", r.URL.Query().Get("saved") == "1"))
}
func (a *app) saveProfile(w http.ResponseWriter, r *http.Request) {
	p := shop{field(r, "name"), field(r, "region"), field(r, "address"), field(r, "phone"), field(r, "hours")}
	if len(p.Name) < 2 || len(p.Name) > 100 || !slices.Contains(regions, p.Region) || len(p.Address) < 4 || len(p.Address) > 255 || len(p.Phone) < 6 || len(p.Phone) > 30 || len(p.Hours) < 2 || len(p.Hours) > 100 {
		a.fail(w, r, validationError("Lengkapi nama toko, wilayah, alamat, nomor kontak, dan jam operasional."))
		return
	}
	_, err := a.db.ExecContext(r.Context(), "UPDATE stores SET name=?,region=?,address=?,phone=?,hours=? WHERE id=?", p.Name, p.Region, p.Address, p.Phone, p.Hours, viewer(r).StoreID)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	redirect(w, r, "/toko/profil?saved=1")
}

func seed(db *sql.DB) error {
	hash, err := bcrypt.GenerateFromPassword([]byte("MandarDemo2026"), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec("INSERT INTO users(name,email,password_hash,role) VALUES ('Penyewa Demo','penyewa@mandarstyle.test',?,'renter') ON DUPLICATE KEY UPDATE id=id", hash); err != nil {
		return err
	}
	seeds := []struct{ Name, Region, Address, Email string }{
		{"Sanggar Sutra Mandar", "Polewali Mandar", "Tinambung, Polewali Mandar", "toko@mandarstyle.test"},
		{"Sanggar Lipa Majene", "Majene", "Banggae, Majene", "majene@mandarstyle.test"},
	}
	products := []struct {
		Shop, Category, Occasion           int
		Name, Description, Contents, Image string
		Price                              int64
	}{
		{0, 0, 0, "Paket Boko Maroon", "Set busana Mandar bernuansa maroon untuk wisuda dan foto keluarga.", "Boko, sarung Lipa’, dan Kaliki", "boko", 150000},
		{1, 2, 2, "Set Bayu Pokko", "Set Bayu Pokko untuk kegiatan dan pentas budaya.", "Bayu Pokko, sarung, dan aksesoris set", "bayu", 125000},
		{0, 4, 3, "Lipa’ Sa’be Tenun", "Sarung tenun Mandar dengan motif geometris untuk melengkapi busana adat.", "Sarung Lipa’ Sa’be", "lipa", 80000},
		{1, 1, 0, "Paket Pasangan", "Set Pasangan dengan sarung dan aksesoris untuk seremoni.", "Busana Pasangan, sarung, dan Kaliki", "", 140000},
		{0, 3, 1, "Paket Pasangan Rawang", "Paket busana untuk acara adat. Tanyakan kecocokan pemakaian kepada toko.", "Busana Pasangan Rawang, sarung, dan aksesoris", "", 220000},
		{1, 5, 1, "Lipa’ Diratte", "Sarung berhias rante di bagian tepi untuk melengkapi busana pernikahan.", "Sarung Lipa’ Diratte", "", 110000},
	}
	for i, s := range seeds {
		var exists int
		if err := tx.QueryRow("SELECT COUNT(*) FROM users WHERE email=?", s.Email).Scan(&exists); err != nil {
			return err
		}
		if exists > 0 {
			continue
		}
		result, err := tx.Exec("INSERT INTO stores(name,region,address,phone,hours) VALUES (?,?,?,?,?)", s.Name, s.Region, s.Address, "080000000000", "Senin–Sabtu, 09.00–17.00 WITA")
		if err != nil {
			return err
		}
		shopID, err := result.LastInsertId()
		if err != nil {
			return err
		}
		if _, err := tx.Exec("INSERT INTO users(name,email,password_hash,role,store_id) VALUES (?,?,?,'store',?)", s.Name, s.Email, hash, shopID); err != nil {
			return err
		}
		for _, p := range products {
			if p.Shop != i {
				continue
			}
			photo := ""
			if p.Image != "" {
				photo = "/static/" + p.Image + ".jpg"
			}
			result, err := tx.Exec("INSERT INTO products(store_id,name,category,occasion,description,package_contents,photo_path,price) VALUES (?,?,?,?,?,?,?,?)", shopID, p.Name, categories[p.Category], occasions[p.Occasion], p.Description, p.Contents, photo, p.Price)
			if err != nil {
				return err
			}
			productID, err := result.LastInsertId()
			if err != nil {
				return err
			}
			dimensions := []string{"M", "L", "XL"}
			if strings.HasPrefix(p.Name, "Lipa’") {
				dimensions = []string{"Semua Ukuran"}
			}
			for _, size := range dimensions {
				stock := 3
				if size == "XL" {
					stock = 1
				}
				if _, err := tx.Exec("INSERT INTO variants(product_id,size,stock) VALUES (?,?,?)", productID, size, stock); err != nil {
					return err
				}
			}
		}
	}
	return tx.Commit()
}
