package main

import (
	"context"
	"database/sql"
	"net/http"
	"slices"
	"time"
)

const ordersSelect = `SELECT o.id,o.store_id,o.total,o.paid,o.status,s.name,s.address,s.hours,s.phone,o.customer,o.phone,o.method,o.start_date,o.end_date,o.created_at
 FROM orders o JOIN stores s ON s.id=o.store_id`

func scanOrder(row rowScanner) (order, error) {
	var o order
	err := row.Scan(&o.ID, &o.StoreID, &o.Total, &o.Paid, &o.Status, &o.Store, &o.Address, &o.Hours, &o.StorePhone, &o.Customer, &o.Phone, &o.Method, &o.Start, &o.End, &o.Created)
	return o, err
}
func readOrders(ctx context.Context, db queryer, clause string, args ...any) ([]order, error) {
	rows, err := db.QueryContext(ctx, ordersSelect+clause, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []order
	for rows.Next() {
		o, err := scanOrder(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, o)
	}
	return result, rows.Err()
}
func (a *app) myOrders(w http.ResponseWriter, r *http.Request) {
	orders, err := readOrders(r.Context(), a.db, " WHERE o.user_id=? ORDER BY o.id DESC", viewer(r).ID)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	a.render(w, r, "orders", "Pesanan saya", orders)
}
func (a *app) storeOrders(w http.ResponseWriter, r *http.Request) {
	orders, err := readOrders(r.Context(), a.db, " WHERE o.store_id=? ORDER BY o.id DESC", viewer(r).StoreID)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	a.render(w, r, "orders", "Kelola pesanan", orders)
}

func readItems(ctx context.Context, db queryer, id int64) ([]orderItem, error) {
	rows, err := db.QueryContext(ctx, `SELECT id,price,name,size,package_contents,qty,checked FROM order_items WHERE order_id=? ORDER BY id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []orderItem
	for rows.Next() {
		var item orderItem
		if err := rows.Scan(&item.ID, &item.Price, &item.Name, &item.Size, &item.Contents, &item.Qty, &item.Checked); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}
func (a *app) orderDetail(w http.ResponseWriter, r *http.Request) {
	u := viewer(r)
	clause, key := "o.user_id", u.ID
	if u.Role == "store" {
		clause, key = "o.store_id", u.StoreID
	}
	o, err := scanOrder(a.db.QueryRowContext(r.Context(), ordersSelect+" WHERE o.id=? AND "+clause+"=?", idFrom(r), key))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	o.Items, err = readItems(r.Context(), a.db, o.ID)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	index := slices.IndexFunc(orderSteps, func(s orderStatus) bool { return s.Key == o.Status })
	a.render(w, r, "order", "Detail pesanan", makeDict("Order", o, "Steps", orderSteps, "Index", index))
}
func (a *app) settle(w http.ResponseWriter, r *http.Request) {
	if field(r, "simulate") != "yes" {
		a.fail(w, r, validationError("Konfirmasi simulasi pelunasan."))
		return
	}
	result, err := a.db.ExecContext(r.Context(), `UPDATE orders SET paid=total WHERE id=? AND user_id=? AND paid<total AND status IN ('pending','confirmed','ready')`, idFrom(r), viewer(r).ID)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if n, err := result.RowsAffected(); err != nil || n == 0 {
		a.fail(w, r, validationError("Pelunasan sudah tercatat atau pesanan tidak dapat dibayar."))
		return
	}
	redirect(w, r, "/pesanan/"+idString(idFrom(r)))
}
func (a *app) updateStatus(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	tx, err := a.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		a.fail(w, r, err)
		return
	}
	defer tx.Rollback()
	storeID := viewer(r).StoreID
	id := idFrom(r)
	if err = storeLock(ctx, tx, storeID); err != nil {
		a.fail(w, r, err)
		return
	}
	var current string
	var paid, total int64
	var start, end time.Time
	err = tx.QueryRowContext(ctx, "SELECT status,paid,total,start_date,end_date FROM orders WHERE id=? AND store_id=? FOR UPDATE", id, storeID).Scan(&current, &paid, &total, &start, &end)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	target := field(r, "status")
	switch {
	case target == "" || (target != nextStatus(current).Key && !(target == "cancelled" && (current == "pending" || current == "confirmed" || current == "ready"))):
		err = validationError("Perubahan status sudah tidak berlaku. Muat ulang detail pesanan.")
	case (target == "confirmed" || target == "ready" || target == "rented") && end.Before(today()):
		err = validationError("Periode sewa sudah berakhir. Batalkan pesanan dan buat jadwal sewa baru.")
	case target == "rented" && (paid < total || today().Before(start)):
		err = validationError("Serah terima dapat dicatat mulai tanggal pengambilan setelah pesanan lunas.")
	case target == "returned":
		var items []orderItem
		items, err = readItems(ctx, tx, id)
		if err == nil {
			for _, item := range items {
				if !slices.Contains(r.PostForm["checked"], idString(item.ID)) {
					err = validationError("Centang pemeriksaan isi paket untuk semua barang sebelum mencatat pengembalian.")
					break
				}
			}
		}
		if err == nil {
			_, err = tx.ExecContext(ctx, "UPDATE order_items SET checked=TRUE WHERE order_id=?", id)
		}
	}
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if _, err = tx.ExecContext(ctx, "UPDATE orders SET status=? WHERE id=? AND store_id=?", target, id, storeID); err != nil {
		a.fail(w, r, err)
		return
	}
	if err = tx.Commit(); err != nil {
		a.fail(w, r, err)
		return
	}
	redirect(w, r, "/toko/pesanan/"+idString(id))
}
