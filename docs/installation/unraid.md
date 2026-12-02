# Installing Kinoria on Unraid

From the Unraid **Docker** tab (6.12 or later), with the provided template or by hand.

## 1. With the Kinoria template

In the Unraid terminal (`>_` icon at the top right):

```sh
mkdir -p /boot/config/plugins/dockerMan/templates-user
curl -fsSL https://raw.githubusercontent.com/Payou6994/kinoria/main/docs/installation/unraid-kinoria.xml \
  -o /boot/config/plugins/dockerMan/templates-user/my-kinoria.xml
```

Then Docker › **Add Container** › Template: `kinoria`. The fields are filled in; check the data folder
(`/mnt/user/appdata/kinoria` by default) and the port (8085), then **Apply**.

## 2. By hand

Docker › **Add Container**:

| Field                     | Value                                                 |
|---------------------------|-------------------------------------------------------|
| Name                      | `kinoria`                                             |
| Repository                | `ghcr.io/payou6994/kinoria:latest`                    |
| Network Type              | `bridge`                                              |
| Extra Parameters          | `--user 99:100`                                       |
| Port (Add… › Port)        | container `8080`, host `8085`                         |
| Path (Add… › Path)        | container `/data`, host `/mnt/user/appdata/kinoria`   |
| Variable (Add… › Variable)| `TZ` = `Europe/Paris`                                 |

`99:100` is Unraid's `nobody` user and `users` group, the usual owners of `appdata`. Before the first start, give them
the folder: `mkdir -p /mnt/user/appdata/kinoria && chown 99:100 /mnt/user/appdata/kinoria`.

## 3. First start

Docker › kinoria › **WebUI** (or `http://<server-address>:8085`) and follow the wizard: administrator, Xtream
provider, TMDb key (optional), categories. Do it right away: as long as no administrator exists, whoever comes first
creates one.

## 4. Hardware transcoding (Intel, optional)

On an Intel processor with an integrated GPU (Quick Sync), Kinoria converts HEVC to H.264 for browsers that cannot
play it. In the container (Edit):

- Add another Path, Port, Variable, Label or Device › **Device**: `/dev/dri`
- Extra Parameters: `--user 99:100 --group-add <GID>`, where `<GID>` is the group owning the GPU: in the terminal,
  `ls -ln /dev/dri`, 4th column of the `renderD128` line.

The **Intel GPU TOP** plugin is not required, but the i915 driver must be loaded (`ls /dev/dri` shows `renderD128`).
Administration › Dashboard then shows "Hardware transcoding: available".

## 5. Updating

Docker › **Check for Updates**, then **apply update** on kinoria. The database is migrated automatically.

## 6. Access from outside

With your usual reverse proxy (Nginx Proxy Manager, SWAG, Traefik…) over HTTPS to `<server>:8085`. No WebSocket;
allow long read timeouts.

## Backup

Administration › Server › "Backup" in Kinoria, or the Appdata Backup plugin on `appdata/kinoria`.
