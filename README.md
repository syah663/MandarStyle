# MandarStyle

Website tugas E-Commerce Kelompok 4 untuk penyewaan busana adat Mandar di Polewali Mandar dan Majene. Aplikasi menggunakan Go, HTML templates, CSS, JavaScript, dan database MySQL. Katalog dan area toko memakai satu database. Pembayaran menggunakan simulasi.

## Menjalankan di Windows dengan Laragon

1. Ekstrak ZIP. Buka folder **MandarStyle** di VS Code. Pastikan terminal berada di folder yang berisi `go.mod`.
2. Pastikan Go **1.24 atau lebih baru** terpasang. Buka ulang terminal setelah instalasi, lalu jalankan `go version` untuk mengecek.
3. Buka Laragon, klik **Start All**, lalu buka Database (HeidiSQL). Dengan pengaturan Laragon bawaan, koneksi MySQL ada di `127.0.0.1`, port `3306`, pengguna `root`, dan kata sandi kosong. Gunakan pengaturan MySQL milikmu bila berbeda.
4. Di tab Query HeidiSQL, jalankan perintah ini satu kali:

   ```sql
   CREATE DATABASE IF NOT EXISTS mandarstyle
     CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;
   ```

5. Di terminal **PowerShell** VS Code, jalankan:

   ```powershell
   $env:DEMO_SEED = "1"
   go run .
   ```

   Pada jalankan pertama, Go mengunduh dependensi. Aplikasi membuat tabel otomatis dan mengisi akun serta katalog demo. Menjalankannya kembali mempertahankan data yang sudah ada.

6. Buka **http://127.0.0.1:8080**. Hentikan server dengan **Ctrl+C**.

Untuk terminal **Command Prompt**, ganti baris PowerShell pengaturan demo dengan:

```bat
set DEMO_SEED=1
go run .
```

Jika MySQL menggunakan port atau kata sandi yang berbeda, setel nilai sebelum `go run .`, misalnya `$env:DB_PORT = "3307"` atau `$env:DB_PASSWORD = "kata-sandi-mysql-anda"` di PowerShell. Variabel yang didukung adalah `DB_HOST`, `DB_PORT`, `DB_USER`, `DB_PASSWORD`, `DB_NAME`, `APP_ADDR`, dan `DEMO_SEED`. Jika port website 8080 sedang dipakai, jalankan `$env:APP_ADDR = "127.0.0.1:8081"`, lalu buka alamat tersebut.

## Akun demo

Ketiga akun memakai kata sandi **MandarDemo2026**.

| Peran | Email |
| --- | --- |
| Penyewa | `penyewa@mandarstyle.test` |
| Toko Polewali Mandar | `toko@mandarstyle.test` |
| Toko Majene | `majene@mandarstyle.test` |

Pengunjung dapat melihat katalog tanpa login dan membuat akun penyewa lewat **Daftar akun**. Akun pengelola toko disiapkan melalui data demo. Untuk presentasi, gunakan browser biasa untuk penyewa dan jendela Incognito untuk toko. Nama toko, harga, dan kontak adalah contoh. Tiga foto contoh berasal dari mockup di proposal. Toko dapat menggantinya atau mengunggah foto pada produk lain.

## Skenario demo

1. Masuk sebagai Penyewa. Pilih **Paket Boko Maroon** dari Sanggar Sutra Mandar.
2. Pilih ukuran, tanggal pengambilan dan pengembalian, lalu klik **Cek ketersediaan** dan **Masukkan ke keranjang**. Satu keranjang berisi busana dari satu toko untuk periode yang sama. Tanggal ambil dan kembali sama dihitung satu hari.
3. Buka **Checkout**, isi data pemesan dan pilih **Bayar lunas** atau **DP 50%**. Setelah simulasi, halaman menampilkan kode booking dan ringkasan pembayaran.
4. Masuk sebagai Toko Polewali Mandar dari sesi browser berbeda. Buka **Pesanan**, pilih booking, lalu klik **Konfirmasi booking** dan **Tandai siap diambil**.
5. Jika memilih DP, buka detail **Pesanan Saya** pada sisi Penyewa dan simulasikan pelunasan.
6. Pada tanggal sewa, toko mencatat serah terima untuk mengubah status menjadi **Disewa**. Toko mencentang kelengkapan paket sebelum mencatat pengembalian. Muat ulang **Pesanan Saya** untuk melihat status terbaru.
7. Uji stok dengan satu set berukuran XL. Coba buat dua checkout untuk ukuran dan tanggal yang sama dari akun berbeda. Checkout kedua menampilkan keterangan stok habis selama set pertama masih dipesan.
8. Akun Toko Majene dapat membuka produknya sendiri. Pesanan Sanggar Sutra Mandar hanya tampil pada akun toko yang menerima booking itu.

## Struktur folder

- `main.go` — konfigurasi, server HTTP, routing, dan pembatasan akses.
- `account.go` — pendaftaran, login, sesi, dan keluar akun.
- `catalog.go` — pencarian, detail busana dan stok per tanggal.
- `rentals.go` dan `orders.go` — keranjang, transaksi booking, pembayaran simulasi, dan status pesanan.
- `store.go` — dashboard, pengelolaan busana, kalender, profil toko, dan data demo.
- `schema.sql` — definisi tabel yang dijalankan saat aplikasi mulai.
- `web/templates` dan `web/static` — tampilan dan aset website, disertakan di dalam aplikasi Go.


## Pembaruan tampilan

Versi ini juga menyempurnakan antarmuka MandarStyle:
- Navigasi desktop dirapikan dan berubah menjadi tombol menu tiga garis pada layar tablet/ponsel.
- Tata letak katalog, filter, kartu busana, halaman detail, formulir, dashboard toko, dan daftar pesanan diperhalus.
- Ukuran kartu dan formulir menyesuaikan layar desktop, tablet, dan ponsel.
- Foto katalog memakai pemotongan gambar yang konsisten; jika file foto tidak ditemukan, tampilan pengganti akan muncul.
- Menu ponsel dapat ditutup dengan memilih tautan, menekan Escape, atau mengetuk area di luar menu.

Foto contoh bawaan tetap dipakai sebagai aset demo. Untuk tampilan katalog yang benar-benar tajam saat dipublikasikan, ganti foto contoh dengan foto asli busana beresolusi tinggi dari masing-masing toko.
