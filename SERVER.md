# Server files

## Build the binary

From the project directory on your Mac, with Go 1.27.4 or newer, run:

```sh
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -o slitherio-linux-amd64 .
```

Upload `slitherio-linux-amd64` to the path below. The binary includes the
web files and runs on the VPS without a Go installation.

## File locations

| What | Where |
| --- | --- |
| Linux binary with embedded web files | `/opt/slitherio/slitherio-linux-amd64` |
| systemd service unit | `/etc/systemd/system/slitherio.service` |
| Nginx site configuration | `/etc/nginx/sites-available/<hostname>` |
| Symlink to the Nginx site configuration | `/etc/nginx/sites-enabled/<hostname>` |

## `/etc/systemd/system/slitherio.service`

```ini
[Unit]
Description=Snake Rooms
After=network.target

[Service]
Type=simple
User=www-data
Group=www-data
WorkingDirectory=/opt/slitherio
Environment=ADDR=127.0.0.1:8083
ExecStart=/opt/slitherio/slitherio-linux-amd64
Restart=always
RestartSec=5

[Install]
WantedBy=multi-user.target
```

## `/etc/nginx/sites-available/<hostname>`

Replace `<hostname>` with your game hostname. If port `8083` is in use, choose
a free port and change it in both files. Enable the HTTPS block once Certbot
has issued the certificate for that hostname.

```nginx
server {
    listen 80;
    server_name <hostname>;

    location /.well-known/acme-challenge/ {
        root /var/www/certbot;
    }

    location / {
        return 301 https://$host$request_uri;
    }
}

server {
    listen 443 ssl;
    server_name <hostname>;

    ssl_certificate /etc/letsencrypt/live/<hostname>/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/<hostname>/privkey.pem;

    location / {
        proxy_pass http://127.0.0.1:8083;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection "upgrade";
        proxy_read_timeout 75s;
    }
}
```
