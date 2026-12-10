package main

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
)

type product struct {
	ID, StoreID, Price                                                                    int64
	Name, Category, Occasion, Description, Contents, Photo, Store, Region, Address, Hours string
	Active                                                                                bool
	Variants                                                                              []variant
}

type variant struct {
	ID    int64
	Size  string
	Stock int
}

type catalogData struct {
	Products                               []product
	Categories, Occasions, Regions         []string
	Query, Category, Occasion, Region, Max string
}

type detailData struct {
	Product    product
	Variant    variant
	Start, End string
	Available  int
	Days       []calendarDay
}
type calendarDay struct {
	Date  string
	Stock int
}

type rowScanner interface{ Scan(...any) error }
type queryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

const productSelect = `SELECT p.id,p.store_id,p.name,p.category,p.occasion,p.description,p.package_contents,
 CASE WHEN p.photo IS NOT NULL THEN CONCAT('/foto/',p.id) ELSE p.photo_path END,
 p.price,p.active,s.name,s.region,s.address,s.hours
 FROM products p JOIN stores s ON s.id=p.store_id`

func scanProduct(s rowScanner) (product, error) {
	var p product
	err := s.Scan(&p.ID, &p.StoreID, &p.Name, &p.Category, &p.Occasion, &p.Description, &p.Contents, &p.Photo, &p.Price, &p.Active, &p.Store, &p.Region, &p.Address, &p.Hours)
	return p, err
}
func listProducts(ctx context.Context, db queryer, condition string, args ...any) ([]product, error) {
	rows, err := db.QueryContext(ctx, productSelect+condition, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var all []product
	for rows.Next() {
		p, err := scanProduct(rows)
		if err != nil {
			return nil, err
		}
		all = append(all, p)
	}
	return all, rows.Err()
}
func listVariants(ctx context.Context, db queryer, productID int64) ([]variant, error) {
	rows, err := db.QueryContext(ctx, "SELECT id,size,stock FROM variants WHERE product_id=? ORDER BY FIELD(size,'S','M','L','XL','Semua Ukuran')", productID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var all []variant
	for rows.Next() {
		var v variant
		if err := rows.Scan(&v.ID, &v.Size, &v.Stock); err != nil {
			return nil, err
		}
		all = append(all, v)
	}
	return all, rows.Err()
}
func (a *app) catalog(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	data := catalogData{Categories: categories, Occasions: occasions, Regions: regions, Query: strings.TrimSpace(q.Get("q")), Category: q.Get("jenis"), Occasion: q.Get("acara"), Region: q.Get("lokasi"), Max: q.Get("maks")}
	clause := ` WHERE p.active=1 AND (?='' OR p.name LIKE CONCAT('%',?,'%') OR s.name LIKE CONCAT('%',?,'%'))
 AND (?='' OR p.category=?) AND (?='' OR p.occasion=?) AND (?='' OR s.region=?) AND (?<=0 OR p.price<=?) ORDER BY p.id`
	max := number(data.Max)
	products, err := listProducts(r.Context(), a.db, clause, data.Query, data.Query, data.Query, data.Category, data.Category, data.Occasion, data.Occasion, data.Region, data.Region, max, max)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	data.Products = products
	a.render(w, r, "catalog", "Sewa busana adat Mandar", data)
}
func (a *app) productDetail(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p, err := scanProduct(a.db.QueryRowContext(ctx, productSelect+" WHERE p.id=? AND p.active=1", idFrom(r)))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	p.Variants, err = listVariants(ctx, a.db, p.ID)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if len(p.Variants) == 0 {
		a.fail(w, r, sql.ErrNoRows)
		return
	}
	q := r.URL.Query()
	v := p.Variants[0]
	if index := slices.IndexFunc(p.Variants, func(row variant) bool { return row.ID == number(q.Get("ukuran")) }); index >= 0 {
		v = p.Variants[index]
	}
	start, end := today(), today()
	if q.Has("ambil") || q.Has("kembali") {
		start, end, err = parsePeriod(q.Get("ambil"), q.Get("kembali"))
		if err != nil {
			a.fail(w, r, err)
			return
		}
	}
	days, available, err := availability(ctx, a.db, v, start, end)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	a.render(w, r, "detail", p.Name, detailData{Product: p, Variant: v, Start: start.Format(dateFormat), End: end.Format(dateFormat), Available: available, Days: days})
}
func (a *app) photo(w http.ResponseWriter, r *http.Request) {
	var data []byte
	u := viewer(r)
	err := a.db.QueryRowContext(r.Context(), "SELECT photo FROM products WHERE id=? AND photo IS NOT NULL AND (active=1 OR store_id=?)", idFrom(r), u.StoreID).Scan(&data)
	if err != nil {
		if err == sql.ErrNoRows {
			http.NotFound(w, r)
		} else {
			a.fail(w, r, err)
		}
		return
	}
	w.Header().Set("Content-Type", http.DetectContentType(data))
	w.Write(data)
}
func parsePeriod(startValue, endValue string) (time.Time, time.Time, error) {
	start, err1 := time.Parse(dateFormat, startValue)
	end, err2 := time.Parse(dateFormat, endValue)
	if err1 != nil || err2 != nil || start.Before(today()) || end.Before(start) || end.After(start.AddDate(0, 0, 29)) || start.After(today().AddDate(1, 0, 0)) {
		return start, end, validationError("Pilih periode mulai hari ini dengan durasi 1–30 hari. Pengambilan dapat dijadwalkan hingga satu tahun ke depan.")
	}
	return start, end, nil
}
func duration(start, end time.Time) int64 { return int64(end.Sub(start)/(24*time.Hour)) + 1 }

func availability(ctx context.Context, db queryer, v variant, start, end time.Time) ([]calendarDay, int, error) {
	rows, err := db.QueryContext(ctx, `SELECT o.start_date,o.end_date,i.qty,o.status FROM order_items i JOIN orders o ON o.id=i.order_id
  WHERE i.variant_id=? AND o.status IN ('pending','confirmed','ready','rented') AND o.start_date<=?
  AND (o.end_date>=? OR (o.status='rented' AND o.end_date<?))`,
		v.ID, end.Format(dateFormat), start.Format(dateFormat), today().Format(dateFormat))
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	days := make([]calendarDay, duration(start, end))
	for i := range days {
		days[i] = calendarDay{Date: start.AddDate(0, 0, i).Format(dateFormat), Stock: v.Stock}
	}
	for rows.Next() {
		var from, to time.Time
		var qty int
		var status string
		if err := rows.Scan(&from, &to, &qty, &status); err != nil {
			return nil, 0, err
		}
		if status == "rented" && to.Before(today()) {
			to = end
		}
		fromDate, toDate := from.Format(dateFormat), to.Format(dateFormat)
		for i := range days {
			if day := days[i].Date; day >= fromDate && day <= toDate {
				days[i].Stock -= qty
			}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	available := v.Stock
	for i := range days {
		days[i].Stock = max(0, days[i].Stock)
		available = min(available, days[i].Stock)
	}
	return days, available, nil
}
func storeLock(ctx context.Context, tx *sql.Tx, id int64) error {
	var found int64
	return tx.QueryRowContext(ctx, "SELECT id FROM stores WHERE id=? FOR UPDATE", id).Scan(&found)
}
func stockMessage(name, size string, available int) error {
	return validationError(fmt.Sprintf("Stok %s ukuran %s pada periode tersebut tersisa %d set. Sesuaikan jumlah atau tanggal sewa.", name, size, available))
}
