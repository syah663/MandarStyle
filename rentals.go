package main

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"time"
)

type cartItem struct {
	ID, VariantID, ProductID, StoreID, Price, Subtotal int64
	Name, Size, Store, Address                         string
	Qty, Stock                                         int
	Start, End                                         time.Time
	Active                                             bool
}

type rentalCart struct {
	Items          []cartItem
	Total, Days    int64
	Store, Address string
	Start, End     time.Time
}

func readCart(ctx context.Context, db queryer, userID int64) (rentalCart, error) {
	var cart rentalCart
	rows, err := db.QueryContext(ctx, `SELECT c.id,c.variant_id,p.id,p.store_id,p.price,p.name,v.size,s.name,s.address,c.qty,v.stock,c.start_date,c.end_date,p.active
 FROM cart_items c JOIN variants v ON v.id=c.variant_id JOIN products p ON p.id=v.product_id JOIN stores s ON s.id=p.store_id
 WHERE c.user_id=? ORDER BY c.id`, userID)
	if err != nil {
		return cart, err
	}
	defer rows.Close()
	for rows.Next() {
		var item cartItem
		if err := rows.Scan(&item.ID, &item.VariantID, &item.ProductID, &item.StoreID, &item.Price, &item.Name, &item.Size, &item.Store, &item.Address, &item.Qty, &item.Stock, &item.Start, &item.End, &item.Active); err != nil {
			return cart, err
		}
		item.Subtotal = item.Price * int64(item.Qty) * duration(item.Start, item.End)
		cart.Items = append(cart.Items, item)
		cart.Total += item.Subtotal
		cart.Start, cart.End, cart.Store, cart.Address = item.Start, item.End, item.Store, item.Address
		cart.Days = duration(item.Start, item.End)
	}
	return cart, rows.Err()
}

func (a *app) cart(w http.ResponseWriter, r *http.Request) {
	c, err := readCart(r.Context(), a.db, viewer(r).ID)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	a.render(w, r, "cart", "Keranjang sewa", c)
}

func lockUser(ctx context.Context, tx *sql.Tx, id int64) error {
	var found int64
	return tx.QueryRowContext(ctx, "SELECT id FROM users WHERE id=? FOR UPDATE", id).Scan(&found)
}

func (a *app) cartTransaction(r *http.Request, fn func(context.Context, *sql.Tx, int64) error) error {
	ctx := r.Context()
	tx, err := a.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	id := viewer(r).ID
	if err := lockUser(ctx, tx, id); err != nil {
		return err
	}
	if err := fn(ctx, tx, id); err != nil {
		return err
	}
	return tx.Commit()
}

func (a *app) addCart(w http.ResponseWriter, r *http.Request) {
	start, end, err := parsePeriod(field(r, "ambil"), field(r, "kembali"))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	id, qty := number(field(r, "variant")), number(field(r, "qty"))
	if qty < 1 || qty > 100 {
		a.fail(w, r, validationError("Jumlah set harus antara 1–100."))
		return
	}
	err = a.cartTransaction(r, func(ctx context.Context, tx *sql.Tx, userID int64) error {
		var storeID int64
		if err := tx.QueryRowContext(ctx, `SELECT p.store_id FROM variants v JOIN products p ON p.id=v.product_id WHERE v.id=?`, id).Scan(&storeID); err != nil {
			return err
		}
		if err := storeLock(ctx, tx, storeID); err != nil {
			return err
		}
		c, err := readCart(ctx, tx, userID)
		if err != nil {
			return err
		}
		if len(c.Items) > 0 {
			if c.Items[0].StoreID != storeID || !start.Equal(c.Start) || !end.Equal(c.End) {
				return validationError("Satu keranjang menggunakan satu toko dan periode sewa yang sama. Selesaikan pesanan atau kosongkan keranjang untuk mengganti toko atau periode.")
			}
			for _, item := range c.Items {
				if item.VariantID == id {
					qty += int64(item.Qty)
				}
			}
		}
		v, name, err := readActiveVariant(ctx, tx, id, storeID)
		if err != nil {
			return err
		}
		_, available, err := availability(ctx, tx, v, start, end)
		if err != nil {
			return err
		}
		if qty > int64(available) || qty > 100 {
			return stockMessage(name, v.Size, min(available, 100))
		}
		var cartID int64
		for _, item := range c.Items {
			if item.VariantID == id {
				cartID = item.ID
				break
			}
		}
		if cartID != 0 {
			_, err = tx.ExecContext(ctx, "UPDATE cart_items SET qty=? WHERE id=?", qty, cartID)
			return err
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO cart_items(user_id,variant_id,qty,start_date,end_date) VALUES (?,?,?,?,?)", userID, id, qty, start.Format(dateFormat), end.Format(dateFormat))
		return err
	})
	if err != nil {
		a.fail(w, r, err)
		return
	}
	redirect(w, r, "/keranjang")
}

func readActiveVariant(ctx context.Context, tx *sql.Tx, id, storeID int64) (variant, string, error) {
	var v variant
	var name string
	err := tx.QueryRowContext(ctx, `SELECT v.id,v.size,v.stock,p.name FROM variants v JOIN products p ON p.id=v.product_id WHERE v.id=? AND p.store_id=? AND p.active=1`, id, storeID).Scan(&v.ID, &v.Size, &v.Stock, &name)
	if errors.Is(err, sql.ErrNoRows) {
		err = validationError("Busana sudah tidak tersedia. Hapus dari keranjang dan pilih busana lain.")
	}
	return v, name, err
}

func (a *app) changeCart(w http.ResponseWriter, r *http.Request) {
	err := a.cartTransaction(r, func(ctx context.Context, tx *sql.Tx, userID int64) error {
		if field(r, "action") == "remove" {
			_, err := tx.ExecContext(ctx, "DELETE FROM cart_items WHERE id=? AND user_id=?", idFrom(r), userID)
			return err
		}
		qty := number(field(r, "qty"))
		if qty < 1 || qty > 100 {
			return validationError("Jumlah set harus antara 1–100.")
		}
		var vID, storeID int64
		var start, end time.Time
		err := tx.QueryRowContext(ctx, `SELECT c.variant_id,p.store_id,c.start_date,c.end_date FROM cart_items c
 JOIN variants v ON v.id=c.variant_id JOIN products p ON p.id=v.product_id WHERE c.id=? AND c.user_id=?`, idFrom(r), userID).Scan(&vID, &storeID, &start, &end)
		if err != nil {
			return err
		}
		if err := storeLock(ctx, tx, storeID); err != nil {
			return err
		}
		v, name, err := readActiveVariant(ctx, tx, vID, storeID)
		if err != nil {
			return err
		}
		_, available, err := availability(ctx, tx, v, start, end)
		if err != nil {
			return err
		}
		if qty > int64(available) {
			return stockMessage(name, v.Size, available)
		}
		_, err = tx.ExecContext(ctx, "UPDATE cart_items SET qty=? WHERE id=? AND user_id=?", qty, idFrom(r), userID)
		return err
	})
	if err != nil {
		a.fail(w, r, err)
		return
	}
	redirect(w, r, "/keranjang")
}

func (a *app) checkoutPage(w http.ResponseWriter, r *http.Request) {
	c, err := readCart(r.Context(), a.db, viewer(r).ID)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if len(c.Items) == 0 {
		redirect(w, r, "/keranjang")
		return
	}
	a.render(w, r, "checkout", "Checkout sewa", c)
}

func (a *app) checkout(w http.ResponseWriter, r *http.Request) {
	customer, phone, method, mode := field(r, "customer"), field(r, "phone"), field(r, "method"), field(r, "mode")
	if len(customer) < 2 || len(customer) > 100 || len(phone) < 6 || len(phone) > 30 || (method != "Transfer Bank" && method != "E-wallet") || (mode != "dp" && mode != "full") || field(r, "terms") != "yes" {
		a.fail(w, r, validationError("Lengkapi nama, nomor kontak, metode pembayaran, dan persetujuan sewa."))
		return
	}
	var orderID int64
	err := a.cartTransaction(r, func(ctx context.Context, tx *sql.Tx, userID int64) error {
		c, err := readCart(ctx, tx, userID)
		if err != nil {
			return err
		}
		if len(c.Items) == 0 {
			return validationError("Keranjang kosong. Periksa Pesanan Saya jika booking baru saja dibuat.")
		}
		storeID := c.Items[0].StoreID
		if err := storeLock(ctx, tx, storeID); err != nil {
			return err
		}
		c, err = readCart(ctx, tx, userID)
		if err != nil {
			return err
		}
		if c.Total != number(field(r, "total")) {
			return validationError("Harga berubah. Buka kembali checkout untuk memeriksa total terbaru.")
		}
		if _, _, err := parsePeriod(c.Start.Format(dateFormat), c.End.Format(dateFormat)); err != nil {
			return err
		}
		for _, row := range c.Items {
			if row.StoreID != storeID || !row.Start.Equal(c.Start) || !row.End.Equal(c.End) {
				return validationError("Keranjang harus memakai satu periode dari satu toko.")
			}
			v, name, err := readActiveVariant(ctx, tx, row.VariantID, storeID)
			if err != nil {
				return err
			}
			_, available, err := availability(ctx, tx, v, row.Start, row.End)
			if err != nil {
				return err
			}
			if row.Qty > available {
				return stockMessage(name, v.Size, available)
			}
		}
		paid := c.Total
		if mode == "dp" {
			paid = (c.Total + 1) / 2
		}
		result, err := tx.ExecContext(ctx, `INSERT INTO orders(user_id,store_id,customer,phone,status,start_date,end_date,total,paid,method)
 VALUES (?,?,?,?,'pending',?,?,?,?,?)`, userID, storeID, customer, phone, c.Start.Format(dateFormat), c.End.Format(dateFormat), c.Total, paid, method)
		if err != nil {
			return err
		}
		orderID, err = result.LastInsertId()
		if err != nil {
			return err
		}
		for _, row := range c.Items {
			_, err := tx.ExecContext(ctx, `INSERT INTO order_items(order_id,variant_id,name,size,package_contents,qty,price)
 SELECT ?,v.id,p.name,v.size,p.package_contents,?,p.price FROM variants v JOIN products p ON p.id=v.product_id WHERE v.id=?`, orderID, row.Qty, row.VariantID)
			if err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, "DELETE FROM cart_items WHERE user_id=?", userID)
		return err
	})
	if err != nil {
		a.fail(w, r, err)
		return
	}
	redirect(w, r, "/pesanan/"+idString(orderID))
}

type order struct {
	ID, StoreID, Total, Paid                                           int64
	Status, Store, Address, Hours, StorePhone, Customer, Phone, Method string
	Start, End, Created                                                time.Time
	Items                                                              []orderItem
}
type orderItem struct {
	ID, Price            int64
	Name, Size, Contents string
	Qty                  int
	Checked              bool
}
type orderStatus struct{ Key, Label, Action string }

var orderSteps = []orderStatus{
	{"pending", "Menunggu Konfirmasi", ""},
	{"confirmed", "Dikonfirmasi", "Konfirmasi booking"},
	{"ready", "Siap Diambil", "Tandai siap diambil"},
	{"rented", "Disewa", "Catat serah terima"},
	{"returned", "Dikembalikan", "Catat pengembalian"},
}

func statusLabel(key string) string {
	for _, s := range orderSteps {
		if s.Key == key {
			return s.Label
		}
	}
	if key == "cancelled" {
		return "Dibatalkan"
	}
	return key
}
func nextStatus(key string) orderStatus {
	for i, s := range orderSteps[:len(orderSteps)-1] {
		if s.Key == key {
			return orderSteps[i+1]
		}
	}
	return orderStatus{}
}
func idString(id int64) string { return strconv.FormatInt(id, 10) }
