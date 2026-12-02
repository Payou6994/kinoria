# Installing Kinoria on a Synology NAS

With **Container Manager** (DSM 7.2 or later), without the command line. Kinoria runs on **Intel or AMD** models
(amd64: DS918+, DS920+, DS923+, DS1621+…) and **64-bit ARM** models (arm64: DS223, DS124, DS423…). Models with an
Intel Celeron processor (J4125, J4025, N5105…) can also transcode with their GPU.

## 1. Install Container Manager

Package Center › **Container Manager** › Install. It creates the `docker` shared folder.

## 2. Create the Kinoria folder

File Station › `docker` › Create a folder **kinoria**, then inside it a folder **data** (the Kinoria database, the
only folder to back up). Create it with the DSM user whose identity Kinoria will take (step 3): that user will own
it, so Kinoria can write to it.

## 3. Find your user ID

Kinoria does not run as administrator: it needs the UID and GID of a NAS user. On most NAS units, the first user
created has UID **1026** and the `users` group has GID **100**. To check (SSH enabled in Control Panel › Terminal &
SNMP): run `id` in an SSH session.

## 4. Create the project

Container Manager › **Project** › Create:

- Project name: `kinoria`
- Path: `/docker/kinoria`
- Source: "Create docker-compose.yml", then paste (replace `1026:100` if your `id` differs):

```yaml
services:
  kinoria:
    image: ghcr.io/payou6994/kinoria:latest
    container_name: kinoria
    restart: unless-stopped
    user: "1026:100"
    ports:
      - "8085:8080"
    volumes:
      - /volume1/docker/kinoria/data:/data
    environment:
      TZ: Europe/Paris
```

Next, then Done: Container Manager downloads the image and starts the project. If the container log says the
database cannot be created ("permission denied"), the `data` folder does not belong to user `1026:100`: File Station ›
right-click on `data` › Properties › Permission, give it Read/Write.

> If your volume is not `volume1`, adjust the paths (File Station › right-click on `docker` › Properties).

## 5. First start

Open `http://<NAS-address>:8085` and follow the wizard: administrator, Xtream provider, TMDb key (optional),
categories. Do it right away: as long as no administrator exists, whoever comes first creates one.

## 6. Hardware transcoding (Intel NAS, optional)

Browsers that cannot play HEVC receive H.264 converted by the NAS GPU. You need the GID of the GPU device: over SSH,
`ls -ln /dev/dri`; the number in the 4th column on the `renderD128` line (for example `937`). Add to the `kinoria`
service of the project (Container Manager › Project › kinoria › Edit):

```yaml
    devices:
      - /dev/dri:/dev/dri
    group_add:
      - "937"   # your renderD128 GID
```

Then Stop and Build the project. Administration › Dashboard shows "Hardware transcoding: available", or the reason
for a failure. The Kinoria apps (TV, Android, iPhone) do not need it: they play the original file.

## 7. Updating

Container Manager › Project › kinoria › Action › **Build** (or Image › `ghcr.io/payou6994/kinoria` › Update, then
restart the project). The database is migrated automatically.

## 8. Access from outside (optional)

Control Panel › Login Portal › Advanced › **Reverse Proxy** › Create:

- Source: HTTPS, `kinoria.your-domain.com`, port 443
- Destination: HTTP, `localhost`, port 8085

Add a certificate (Security › Certificate, Let's Encrypt) for this name. No WebSocket needed. In the rule's "Custom
Header" tab, add `X-Forwarded-Proto` = `https` (session cookie marked "Secure"); tick HSTS in Security › Advanced if
your whole NAS uses HTTPS.

## Backup

Administration › Server › "Backup" in Kinoria, or Hyper Backup on the `docker/kinoria/data` folder (project stopped
for a consistent file copy).
