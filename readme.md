# fb-scrape

CLI Go untuk download media Facebook dan scraping profil pengguna memakai `cookies.txt` yang sudah valid.

## Fokus Fitur

- `download`: ambil media gambar/video dari URL Facebook Reel/Post, lalu simpan file dan `manifest.json`
- `profile`: lookup username/profile URL, ambil metadata profil dan post terbaru ke `profile.json`
- dump JSON terstruktur dan artefak mentah (`_raw/`) untuk debug

## Tak Lagi Didukung (dilarang)

- posting otomatis
- posting manual dari CLI
- login otomatis
- refresh session dari `creds.json`

Tool ini sekarang hanya jalan jika `cookies.txt` sudah ada dan masih valid.

## Batasan

- Tool ini hanya untuk akun, Page, dan konten yang memang bisa Anda akses dengan sesi login Anda sendiri.
- Tidak ada Graph API di sini; scraping memakai browser automation dengan `chromedp`.
- `cookies.txt` sangat sensitif dan tidak boleh dibagikan.

## Instalasi

```powershell
go mod tidy
go build -o fb-scrape.exe .
```

## Penggunaan

```powershell
.\fb-scrape.exe download --url "https://www.facebook.com/reel/123" --cookies .\cookies.txt --out .\output
.\fb-scrape.exe profile --username "zuck" --cookies .\cookies.txt --out .\output
```

Flag umum:

- `--cookies=.\cookies.txt` path cookie Netscape yang wajib valid
- `--raw=true` simpan HTML dan hasil ekstraksi mentah
- `--timeout=90s` timeout browser/job
- `--headless=true` jalankan browser tanpa UI
- `--browser="edge.exe"` override browser executable

Flag khusus `download`:

- `--url` URL Reel/Post Facebook yang ingin diunduh

Flag khusus `profile`:

- `--username` username Facebook atau URL profil
- `--limit-posts=10` jumlah post profil yang diambil
- `--limit-comments=20` jumlah komentar level atas yang diambil

## Cookies

- Format cookie yang dipakai adalah Netscape `cookies.txt`
- Cookie penting seperti `c_user` dan `xs` harus ada dan belum expired
- Jika cookie invalid atau hilang, command akan berhenti dan meminta Anda memperbarui `cookies.txt` secara manual

Output utama:

- `manifest.json`
- `profile.json`

## Catatan Implementasi

- Browser automation memakai `chromedp` dengan Edge/Chrome lokal.
- Downloader membersihkan file partial jika unduhan gagal.
- Path output JSON dinormalisasi ke slash (`/`) agar lebih stabil lintas platform.
