# FileDrop LAN (Go)

Run a small Go server on your Mac/Windows machine. From a phone (or another device) on the same Wi‑Fi/LAN, open the printed URL (or scan the QR code), drag-and-drop files, and the desktop app saves them into a local folder.

## Run (dev)

```bash
go run . -port 8080 -dir ./uploads
```

After startup, the app prints a LAN URL and an ASCII QR code. Open that URL from your mobile browser.

## QR code example

Example terminal output showing the URL and QR code:

![QR code screenshot](./Screenshot\ 2026-04-02\ at\ 09.25.55.png)

## Build

macOS:

```bash
GOOS=darwin GOARCH=amd64 CGO_ENABLED=0 go build -o filedrop-macos .
```

Windows:

```bash
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -o filedrop-windows.exe .
```

## How uploads work

- The server generates a random `token` each time it starts.
- The web page uploads to `POST /upload?token=...`.
- Uploads stream to disk (they are not fully buffered in memory).
- Filenames are sanitized and written into the `-dir` folder.

## Notes

- The phone must be on the same LAN as the desktop (same Wi‑Fi).
- If uploads fail, confirm the desktop is reachable at the printed IP/port and that your firewall allows inbound connections.

For large files, increase the upload limit:

```bash
go run . -port 8080 -dir ./uploads -maxUploadMB 1024
```

# FileDrop-LAN
