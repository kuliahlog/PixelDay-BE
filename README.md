# Backend PixelDay

API REST PixelDay ditulis dengan Go dan menyimpan akun, sesi, serta jurnal di MongoDB. Aplikasi Flutter hanya mengakses API; URI MongoDB dan sandi database hanya digunakan oleh backend.

## Isi

- [Kebutuhan](#kebutuhan)
- [Menjalankan lokal](#menjalankan-lokal)
- [Variabel lingkungan](#variabel-lingkungan)
- [Akun demo dan seed](#akun-demo-dan-seed)
- [Endpoint](#endpoint)
- [Tes](#tes)
- [MongoDB Atlas dan Compass](#mongodb-atlas-dan-compass)
- [Deploy ke Render](#deploy-ke-render)
- [Keamanan](#keamanan)

## Kebutuhan

- Go 1.26 atau lebih baru
- MongoDB 8 atau MongoDB Atlas
- Docker Compose (opsional, untuk menjalankan API di belakang Caddy)

## Menjalankan lokal

Dari direktori yang berisi `go.mod` (`backend/` di workspace Flutter), isi `MONGODB_URI` dan `MONGODB_DATABASE` di `.env` untuk MongoDB lokal atau Atlas. Jika file belum ada, salin `.env.example`. Variabel yang sudah diekspor di terminal atau diatur di Render lebih diutamakan daripada isi `.env`.

`main.go` memuat konfigurasi dan menjalankan server. Package `internal/api` menangani rute, indeks MongoDB, autentikasi, jurnal, dan seed. Untuk menjalankan sekali tanpa pemantau, gunakan `go run .` atau `go run main.go`.

### Pengembangan dengan Air

Pasang [Air](https://github.com/air-verse/air) sekali jika belum tersedia:

```bash
go install github.com/air-verse/air@v1.68.0
export PATH="$PATH:$(go env GOPATH)/bin"
```

Dari direktori backend, jalankan `air` **sebagai pengganti** `go run .`. Tunggu log `PixelDay siap`. Biarkan terminal terbuka. Saat file Go, `go.mod`, `go.sum`, atau `.env` berubah, Air membangun ulang dan memulai ulang proses. File tes dikecualikan. Tekan `Ctrl+C` untuk berhenti.

API berjalan pada port `8080` secara default. Periksa koneksi database dari terminal lain:

```bash
curl -i http://127.0.0.1:8080/health
```

Respons sehat adalah `204 No Content`. Server membuat indeks MongoDB saat mulai. Untuk port lain, atur `PORT`; variabel `HOST` bersifat opsional.

Untuk Android Emulator, jalankan `flutter run` di root repo Flutter. Mode debug memakai `http://10.0.2.2:8080` untuk mengakses server di laptop tanpa `adb reverse`.

### Docker Compose dan HTTPS

Compose menjalankan API dan Caddy. Salin contoh konfigurasi, lalu isi nilai privat di `.env`:

```bash
cp .env.example .env
```

Isi setidaknya `MONGODB_URI`, `MONGODB_DATABASE`, dan `API_DOMAIN`. Arahkan DNS domain ke host Docker dan buka port TCP 80 serta 443 sebelum menjalankan:

```bash
docker compose up --build -d
curl -i 'https://<domain>/health'
```

Ganti `<domain>` dengan nilai `API_DOMAIN`. Caddy mengurus sertifikat TLS; volume `certificates` menyimpan data sertifikat. Jangan commit `.env`.

## Variabel lingkungan

| Variabel | Wajib | Kegunaan |
|---|---:|---|
| `MONGODB_URI` | Ya | URI koneksi MongoDB untuk driver Go. |
| `MONGODB_DATABASE` | Ya | Nama database, misalnya `pixelday`. |
| `PORT` | Tidak | Port HTTP; default `8080`, Render mengisinya otomatis. |
| `HOST` | Tidak | Jika kosong, gunakan `127.0.0.1` saat `.env` tersedia atau semua interface saat memakai environment server tanpa file. |
| `DEMO_PASSWORD_A` | Saat seed | Sandi akun demo A, 12–72 byte. |
| `DEMO_PASSWORD_B` | Saat seed | Sandi akun demo B, 12–72 byte dan harus berbeda dari A. |
| `API_DOMAIN` | Hanya Compose | Domain yang dilayani Caddy. |

## Akun demo dan seed

Seed adalah perintah eksplisit, bukan bagian dari startup API. Jalankan sekali terhadap database tujuan:

```bash
export MONGODB_URI='mongodb://127.0.0.1:27017'
export MONGODB_DATABASE='pixelday'
(
  read -r -s -p 'Sandi demo A: ' DEMO_PASSWORD_A; echo
  read -r -s -p 'Sandi demo B: ' DEMO_PASSWORD_B; echo
  export DEMO_PASSWORD_A DEMO_PASSWORD_B
  go run . seed
)
```

Seed membuat akun `demo-a@pixelday.app` dan `demo-b@pixelday.app`. Akun A memperoleh delapan jurnal contoh untuk 2026; akun B mulai kosong. Seed aman dijalankan ulang untuk data yang sama dan **tidak** mengganti sandi akun yang sudah ada. Jika sandi berbeda dari akun yang sudah tersimpan, seed berhenti dengan error. Jangan menjalankan seed produksi tanpa sengaja.

Untuk Atlas, jalankan seed dari komputer yang IP-nya diizinkan pada Atlas. Gunakan URI Atlas hanya di environment lokal sementara atau pengelola rahasia; jangan menaruhnya di perintah yang tersimpan, file yang dilacak Git, atau chat.

## Endpoint

Semua endpoint selain `/health` memakai awalan `/api/v1`.

| Metode | Path | Keterangan |
|---|---|---|
| `GET` | `/health` | `204` jika MongoDB dapat dijangkau, selain itu `503`. |
| `POST` | `/api/v1/auth/register` | Pendaftaran publik dengan `email` dan `password` (minimal 8 karakter, maksimal 72 byte UTF-8). `201` mengembalikan sesi seperti login; `409 email_taken` jika email sudah terdaftar. |
| `POST` | `/api/v1/auth/login` | Email dan password; mengembalikan identitas, access token, refresh token, dan masa berlaku. |
| `POST` | `/api/v1/auth/refresh` | Rotasi refresh token; kirim `{"refresh_token":"..."}`. Token lama langsung tidak berlaku. |
| `POST` | `/api/v1/auth/logout` | Cabut sesi dengan bearer token dan refresh token yang cocok. |
| `GET` | `/api/v1/journal-entries?year=2026` | Daftar jurnal tahunan milik sesi aktif. |
| `POST` | `/api/v1/journal-entries` | Buat jurnal harian. |
| `PATCH` | `/api/v1/journal-entries/{id}` | Ubah satu atau beberapa field. Kirim `If-Match` berisi nilai `updated_at` awal, diapit tanda kutip ganda, agar perubahan versi baru tidak tertimpa. |
| `DELETE` | `/api/v1/journal-entries/{id}` | Hapus jurnal milik sesi aktif. |

Untuk operasi jurnal, kirim `Authorization: Bearer <access_token>`. POST dan PATCH memakai JSON dengan field `entry_date`, `mood`, `title`, `body`, `activity`, dan `energy`. Mood yang diterima: `happy`, `normal`, `sad`, `angry`, `tired`; energi harus bilangan bulat 1–5. Judul dibatasi 80 grafem, cerita 2.000, aktivitas 100.

Respons umum: `400 invalid_input`, `401 unauthorized`, `404 not_found`, `409 date_conflict`, `412 entry_changed`, `503 unavailable`. Entri hanya dapat dibaca atau diubah oleh pemiliknya; tanggal jurnal unik per akun.

Lihat [kontrak OpenAPI](https://github.com/kuliahlog/PixelDay/blob/ed7c4e85a3c6e30e297983f6e4e42919122ee2d2/docs/sprint/radit/openapi.yaml) di repo Flutter.

## Tes

```bash
go vet ./...
TEST_MONGODB_URI='mongodb://127.0.0.1:27017' go test -race -count=1 -v ./...
```

Tes MongoDB memakai database acak berawalan `pixelday_test_` dan menghapusnya setelah tes. Tanpa `TEST_MONGODB_URI`, tes integrasi MongoDB dilewati. Jangan arahkan variabel tes ke database berisi data penting.

## MongoDB Atlas dan Compass

1. Di Atlas, siapkan cluster (M0 cocok untuk prototipe) dan pengguna database khusus aplikasi dengan role `readWrite` pada `pixelday`. Backend membuat koleksi dan indeks saat startup.
2. Pada **Network Access**, izinkan IP komputer lokal agar Compass dan perintah seed dapat tersambung. Atlas menolak koneksi dari IP yang tidak ada di access list.
3. Pilih cluster **Connect → MongoDB Compass**, lalu salin URI yang disediakan. Masukkan ke Compass, ganti placeholder password di Compass, dan sambungkan.
4. Untuk backend Render, tambahkan juga rentang IP outbound service Render ke Atlas access list. Ambil rentangnya dari halaman service Render → **Connect → Outbound**. Jangan membuka akses database untuk semua IP (`0.0.0.0/0`).

Compass akan menampilkan koleksi `users`, `sessions`, dan `journal_entries` setelah backend membuat indeks/menyimpan data. Jangan bagikan screenshot yang memperlihatkan kredensial atau token.

## Deploy ke Render

Pilih **New → Web Service** dan hubungkan repo `kuliahlog/PixelDay-BE`. Atur:

| Pengaturan | Nilai |
|---|---|
| Branch | `main` |
| Root Directory | Kosongkan; `go.mod` berada di root repo |
| Runtime | Go |
| Build Command | `go build -o pixelday .` |
| Start Command | `./pixelday` |
| Health Check Path | `/health` |

Tambahkan variabel berikut pada **Environment** service Render:

```text
MONGODB_URI=<URI Atlas>
MONGODB_DATABASE=pixelday
```

Jangan menambahkan `DEMO_PASSWORD_A` atau `DEMO_PASSWORD_B` sebagai variabel runtime permanen. Startup API tidak memerlukan keduanya. Setelah service dibuat, salin rentang IP outbound Render ke Atlas **Network Access**. Jika deploy awal gagal karena koneksi Atlas belum diizinkan, tambahkan rentang tersebut lalu lakukan **Manual Deploy → Deploy latest commit**.

Setelah deploy berhasil, cek `https://<nama-service>.onrender.com/health`; respons yang diharapkan `204`. Jalankan seed terhadap Atlas secara terpisah sesuai [langkah seed](#akun-demo-dan-seed), setelah IP lokal diizinkan. Uji login dan CRUD dengan akun demo, lalu gunakan `https://<nama-service>.onrender.com` sebagai `API_BASE_URL` Flutter, tanpa `/api/v1` atau URI MongoDB.

Render Free dapat tidur setelah 15 menit tanpa trafik dan memerlukan waktu untuk bangun saat ada request baru. Ini dapat menyebabkan request pertama terasa lambat; pertimbangkan paket selalu aktif jika aplikasi dipakai untuk demo langsung.

## Keamanan

- Jangan commit `.env`, connection string, password, access token, atau refresh token.
- Gunakan database user Atlas khusus aplikasi; jangan gunakan akun Atlas untuk login aplikasi.
- Batasi Atlas IP access list ke IP yang dibutuhkan: komputer pengelola dan rentang outbound Render.
- API memakai bcrypt untuk password serta menyimpan hash token, bukan token mentah, di MongoDB.
- Untuk permintaan API dari Flutter, gunakan URL HTTPS publik Render. Flutter tidak boleh menerima `MONGODB_URI`.
