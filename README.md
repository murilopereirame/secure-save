<p align="center">
  <img src="web/public/icon.svg" alt="" width="112" />
</p>
<h1 align="center">Secure Save</h1>
<p align="center">
  Keeps every version of your game saves, encrypted, on the cloud storage of your choice.<br />
  It runs on your own Linux machine and works with any console that can send a file over HTTP.
</p>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/saves-dark.png" />
  <img src="docs/screenshots/saves-light.png" alt="The list of games. Each has its cover, its console, how many versions are kept, and whether it is backed up. A bar at the top shows the backup in progress." />
</picture>

- **Any console.** Each one gets its own key and sends its saves to a [small HTTP API](docs/api.md). A PS5 can be added through [ps5upload](https://github.com/phantomptr/ps5upload).
- **Any provider.** Storage is set up on the web page, using [rclone](https://rclone.org). You can move to another provider later: every version is copied and checked before the switch, and the old copy is left alone.
- **Encrypted.** Saves are stored with [restic](https://restic.net), so the provider only sees encrypted data.

## Screenshots

The page comes in neutral, blue and green, each in light and dark. It starts in neutral and follows your device until you pick something else in the **Theme** menu. These show blue, with made-up games.

| | Light | Dark |
| --- | --- | --- |
| Saves | ![Saves, light](docs/screenshots/saves-light.png) | ![Saves, dark](docs/screenshots/saves-dark.png) |
| Versions of a game | ![Versions of a game, light](docs/screenshots/versions-light.png) | ![Versions of a game, dark](docs/screenshots/versions-dark.png) |
| Consoles | ![Consoles, light](docs/screenshots/consoles-light.png) | ![Consoles, dark](docs/screenshots/consoles-dark.png) |
| Plugins | ![Plugins, light](docs/screenshots/plugins-light.png) | ![Plugins, dark](docs/screenshots/plugins-dark.png) |
| Cloud storage | ![Cloud storage, light](docs/screenshots/storage-light.png) | ![Cloud storage, dark](docs/screenshots/storage-dark.png) |
| On a phone | <img src="docs/screenshots/phone-light.png" alt="Saves on a phone, light" width="260" /> | <img src="docs/screenshots/phone-dark.png" alt="Saves on a phone, dark" width="260" /> |

## Install

You need Linux with Docker Compose 2.20 or newer. Run these as the user with id 1000, which the containers also use:

```sh
git clone https://github.com/murilopereirame/secure-save
cd secure-save
./setup.sh
docker compose up -d
docker compose logs app
```

The last command shows a setup code. Open `http://<your server>:8080`, enter the code to create your account, then connect your storage and add a console.

Afterwards, do two things:

1. On the Cloud storage page, download the **recovery sheet** and keep it away from the server. Without the encryption password on it, nobody can open your backups.
2. Keep a copy of `.env`. It protects the settings in `./data`.

To update, run `git pull && docker compose pull && docker compose up -d`.

### Providers that need a browser

Google Drive, OneDrive, Dropbox and a few others ask for a token. The page shows an `rclone authorize` command: run it on a computer that has a browser and [rclone](https://rclone.org/downloads/), then paste the result.

## Add a PS5

Secure Save can pull saves from [ps5upload](https://github.com/phantomptr/ps5upload). Open the Plugins page, connect PS5 Upload, and enter the addresses of ps5upload and of your PS5. Every profile on the PS5 is backed up, unless you pick some of them there. If you already run ps5upload somewhere on your home network, that is all: add the address of your Secure Save server to its `PS5UPLOAD_ALLOW_IP`.

This example runs ps5upload next to Secure Save, with its own address on your home network so it can find the console. The server must be **wired** to your router, because this kind of network (macvlan) does not work over most Wi-Fi. Run `mkdir -p data/ps5upload`, save this as `compose.override.yaml`, which Compose picks up by itself, and run `docker compose up -d`:

```yaml
services:
  ps5upload:
    image: ghcr.io/phantomptr/ps5upload-engine-webui:latest
    restart: unless-stopped
    user: "1000:1000"
    environment:
      PS5UPLOAD_ALLOW_IP: 192.168.1.0/24,172.30.50.0/28
      PS5UPLOAD_PKG_HOST_IP: 192.168.1.240
    volumes:
      - ./data/ps5upload:/data
    networks:
      backend:
      lan:
        ipv4_address: 192.168.1.240

networks:
  lan:
    driver: macvlan
    driver_opts:
      parent: eth0
    ipam:
      config:
        - subnet: 192.168.1.0/24
          gateway: 192.168.1.1
```

On the Plugins page, ps5upload's address is then `http://ps5upload:19113`, which is already filled in.

Change these to match your network. `ip -4 route` on the server shows the first three:

| In the example | What it is |
| --- | --- |
| `eth0` | The server's network interface |
| `192.168.1.1` | Your router |
| `192.168.1.0/24`, twice | Your network's range |
| `192.168.1.240`, twice | A free address for ps5upload, outside the range your router hands out |

Keep `172.30.50.0/28`: it is the network between the containers, and the same as `BACKEND_SUBNET` in `.env`.

- ps5upload has no password. Anyone on your home network can open it at `http://<its address>:19113`.
- The server itself, Secure Save included, can't reach that address. That is how macvlan works. Other devices can, and Secure Save uses `http://ps5upload:19113` instead.
- Secure Save talks to ps5upload only over HTTP, and pulls changed saves every 10 minutes unless you choose otherwise. Close the game first: a save that is in use, or was written in the last 3 minutes, waits for the next round.
- Before a save is put back, the one on the PS5 is backed up. If that fails, nothing is replaced.
- Saves of PS5 games and of PS4 games on a PS5 are included. Those of emulators on the PS5 are not.

## Titles and covers

These come from your consoles. When one sends only a game's id, or a PS5 game was deleted, Secure Save can look up the rest online. This is off until you turn on **Online titles and covers** on the Plugins page.

| Console | Titles from | Covers from |
| --- | --- | --- |
| PS5, PS4 | [PlayStation-Titles](https://github.com/andshrew/PlayStation-Titles) | PlayStation Store, found through [game-store-catalog](https://github.com/Ephellon/game-store-catalog) |
| PS3 | [libretro-database](https://github.com/libretro/libretro-database) | [aldostools](https://github.com/aldostools/Resources) |
| PS2 | [PCSX2](https://github.com/PCSX2/pcsx2) | [ps2-covers](https://github.com/xlenore/ps2-covers) |
| PS1 | [Games-Thumbnail](https://github.com/OniMock/Games-Thumbnail) | [psx-covers](https://github.com/xlenore/psx-covers) |
| PSP | [Games-Thumbnail](https://github.com/OniMock/Games-Thumbnail) | [HexFlow-Covers](https://github.com/andiweli/HexFlow-Covers) |
| PS Vita | [esde-vita3k](https://github.com/BinaryQuantumSoul/esde-vita3k), [libretro-database](https://github.com/libretro/libretro-database) | [HexFlow-Covers](https://github.com/andiweli/HexFlow-Covers) |
| Xbox | [xbox-covers](https://github.com/igiteam/xbox-covers), [MobCat's list](https://github.com/MobCat/MobCats-original-xbox-game-list) | [xbox-covers](https://github.com/igiteam/xbox-covers) |
| Xbox 360 | [x360db](https://github.com/xenia-manager/x360db) | [x360db](https://github.com/xenia-manager/x360db) |
| GameCube, Wii, N64, NES, SNES, Game Boy, Game Boy Color, Game Boy Advance, Mega Drive | [libretro-database](https://github.com/libretro/libretro-database) | [libretro-thumbnails](https://github.com/libretro-thumbnails/libretro-thumbnails) |
| PC | Steam, through [game-store-catalog](https://github.com/Ephellon/game-store-catalog) | Steam |
| Switch | [titledb](https://github.com/blawar/titledb) | Nintendo eShop, found through [titledb](https://github.com/blawar/titledb) |

- Lists of titles are downloaded whole, so they don't show which games you have. Covers are fetched one by one, so GitHub and the picture servers of PlayStation, Nintendo and Steam can see which ones you ask for, and your address.
- Games are found by the console's own id, such as `SLUS-20312` or `RMGE01`. NES, SNES, Game Boy, Game Boy Color and Mega Drive games have no such id, so they are found by name, such as `Super-Metroid`. PC games are found by Steam number or by name.
- Whatever a console sends later replaces what was found online.
- These lists are made by volunteers and don't have every game. One that isn't found is tried again after a week. The Switch list is the largest, a download of 28 MB.

## Security

- Only the web page is published. rclone's control port and restic are on a network without internet access or published ports.
- The page speaks plain HTTP. At home that is usually fine, but passwords and console keys can be read by others on the same network. Do not open the port to the internet: use a VPN, or a reverse proxy with HTTPS, and then set `COOKIE_SECURE=true` and `APP_BIND=127.0.0.1` in `.env`.
- A console's key can send saves and read saves of the same kind of console. It can't delete anything, change settings or see other consoles.
- Provider settings that run commands or read files on the server are not offered or accepted.

## Extend it

- **From a console:** a homebrew only needs the [HTTP API](docs/api.md).
- **From the server:** when another service can already read a console's saves, Secure Save can pull from it. That takes one small Go type and a Compose override: see [docs/sources.md](docs/sources.md).

## Develop

Needs Go, Node.js, and `rclone` and `restic` for the tests.

```sh
(cd web && npm ci && npm run build)
go test ./...
docker build -t secure-save .
```

`APP_IMAGE=secure-save docker compose up -d` runs your own build. `npm run dev` in `web/` serves the page against an app on port 8080.

## License

[GPL-3.0](LICENSE). The image contains restic (BSD 2-Clause), and the page uses components from [shadcn/ui](https://ui.shadcn.com) (MIT).
