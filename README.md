# Server manager

Turns an Android phone into a small server: the app starts and watches servers that run in
[Termux](https://termux.dev), without root. It runs native servers and Docker Compose projects, and publishes them to
other devices with QR codes over a hotspot. It is in development: the
[phone test](docs/PHONE_TEST.md) lists what a real phone still has to prove.

- `app/`, `core/`: the Android app (Kotlin, Jetpack Compose, Material 3).
- `agent/`: a Go program that the app installs in Termux. It runs the servers and only listens on `127.0.0.1`.
- `docs/`: see [Build an image for a phone](docs/BUILD_IMAGE.md) and [Phone test](docs/PHONE_TEST.md).

**Using the app:** read the [user guide](docs/USER_GUIDE.md).

Everything builds inside Docker; nothing but Docker
(and `make`) is needed on the host.

## Screenshots

| Servers | A server and its log | Publish |
|---|---|---|
| ![The list of servers, with one running](docs/images/servers.png) | ![A running server with its address and log](docs/images/server-detail.png) | ![The QR code that devices scan to open the server](docs/images/publish.png) |

## Install the app

You need a phone with a 64-bit ARM processor and Android 8 or later, and Termux from
[F-Droid](https://f-droid.org/packages/com.termux/) or its GitHub releases, not from Google Play.

1. On the Releases page of this repository, download the `.apk` file of the newest release, and `SHA256SUMS`. The `.aab`
   file is for app stores and `mapping.txt` for developers.
2. Optional, on a PC, in the folder with both files: `sha256sum -c SHA256SUMS --ignore-missing` must say `OK` for the APK.
3. Open the APK on the phone and allow your browser or file manager to install apps when Android asks.
4. Open the app and follow the setup. The [user guide](docs/USER_GUIDE.md) says what comes next.

**Update:** install the newer APK over the old one, then open the app: it installs its new agent into Termux. Servers and
their data stay. Android refuses an APK that is older, or signed with another key, such as a debug build over a release.

**Uninstall:** stop your servers first, and make [backups](docs/USER_GUIDE.md#back-up-restore-and-share) of what you want
to keep. Removing the app does not remove anything in Termux. To remove that too, run in Termux:

```bash
~/phone-server-host/agent/agent stop
```

and then delete the folder `~/phone-server-host` with everything in it, which includes all servers and their saved data,
or uninstall Termux. `proot-distro list` shows Linux distributions that servers used (`phone-...`).

## Commands

```bash
make image      # build the dev image (once, and after Dockerfile changes)
make check      # tests of the agent and the app, and lint
make dev        # debug APK in dist/<app>-<version>-<yyyymmddhhmm>.apk (versionName `<version>-YYYYMMDDHHmm`, versionCode `yyMMddHH`)
make install    # install on a device/emulator
make push-image FILE=image.tar.gz CODE=...  # send an image to the app (Images → Receive from a PC)
make release    # signed APK and AAB (needs signing, see below)
make help       # every target
```

CI runs the same targets with `RUN= AGENT_RUN="cd agent &&"` (no Docker wrapper).

The containers run as your user. `make` passes it on; a direct `docker compose` command needs
`env UID="$(id -u)" GID="$(id -g)"` in front if your user id is not 1000. If Docker caches made by an older version of
this project give permission errors, remove the volumes with `docker compose down --volumes`; they are filled again.

## Add a server

Fill in the form in the app, or paste its text:

```yaml
id: my-server
name: My server
runtime: native
dir: ~/my-server            # optional; otherwise a folder of its own
install: ["npm ci"]         # optional; runs once, and again when it changes
start: node server.js       # gets PORT in its environment
port: 8080                  # 1024 or higher
health: /health             # optional; otherwise only the port is checked
protocol: tcp               # udp for a server that only speaks UDP: it counts as running while its program runs
data: [save]                # optional; with dir, what a backup saves from it
env: { MODE: fast }         # values of names like *_PASSWORD or *_TOKEN are hidden in the log
```

To run it inside a Linux distribution, use `runtime: distro` and, for example, `distro: debian:stable`. The first start
downloads it. The server sees its folder as `/srv`; only what is there is kept when `install` or `distro` changes, and saved
in a backup.

## Add a Docker Compose project

1. **Images**: install Docker support (once, needs internet), then import the file made with `docker save`. It must be
   for `linux/arm64`: see [Build an image for a phone](docs/BUILD_IMAGE.md).
2. **Servers → Add a server → Compose**: choose `compose.yaml` and, if there is one, `.env`. **Check** says what does not
   fit a phone.
3. **Publish server**: choose how other devices connect and scan the QR codes with them.

Docker ignores this optional block, which tells the app more:

```yaml
x-phone-host:
  service: web                     # the one that devices open; otherwise the app finds it
  port: 8080                       # otherwise the first port of that service
  health: /health                  # otherwise only the port is checked
  protocol: udp                    # of port; otherwise what the ports of the file say
  join: "https://{host_ip}:8080"   # otherwise http and the port
  tls: volumes/data/config/tls     # gets cert.pem and key.pem for the address of this phone
```

What is different from Docker on a PC:

- Containers use the network of the phone directly. `443:8080` means 8080, ports below 1024 do not work, and a port for
  `127.0.0.1` can be reached by other devices if the server listens on all addresses.
- Containers are not isolated: an image can read your other files in Termux.
- Images are never built, and never downloaded by themselves. Import each one from a file, a PC or a registry.
- Volumes are folders in `~/phone-server-host/projects/<id>/volumes`, and they survive a new image.

## Update, back up and share

- **Newer build**: import an image with the same name, then **Replace and restart**. **Images → Roll back** returns to the
  older build, but not to older data.
- **Backup**: the files, settings and saved data of one server, encrypted with your password. On a PC:
  `age -d my-server.backup.age | tar -xz`. A native server with a `dir` of its own only saves the folders in `data`.
  **Images are not in it**: keep the file that you imported an image from, or know where it comes from, and import it
  again on a new phone. Without it, a Compose server cannot start there.
- **Bundle**: the Compose files and the image, for other people. Values of variables such as `*_PASSWORD` are left out.
- **Git**: gets a repository with a `compose.yaml`. Updating keeps `.env`, saved data and the files that you changed.

## Hotspots

Android decides what an app may do:

| | Phone hotspot | App hotspot |
|---|---|---|
| Name and password | Yours. Type them once, because apps cannot read them | Android chooses. You can from Android 16 QPR2 |
| Hidden network | A switch, for the QR code | Shown, but no app can change it |
| 2.4 or 5 GHz | In the settings of Android | From Android 16 |

If other devices do not find the app hotspot, scan its QR code, or use the phone hotspot.

## Documentation

The Markdown files of the repository are also a site with navigation and search (`mkdocs.yml`).

```bash
make docs-serve   # browse it at http://127.0.0.1:8000; it reloads when a file changes. DOCS_PORT changes the port
make docs         # build it into build/docs-site, and fail on a broken link
```

A new page goes into `docs/` and into `nav` in `mkdocs.yml`. After a change in `tools/docs/`, run `make image`.

Every final release publishes its documentation with [mike](https://github.com/jimporter/mike) into the `gh-pages`
branch (pre-releases do not). There is one version for each `x.y`, which a patch release replaces, and `latest` is the
newest. To put the site online, once after the first release: **Settings → Pages → Deploy from a branch → `gh-pages`**.
Everybody can then read it, also the phone test.

## App parameters

The name, id and URL are build parameters. Precedence: `-P` Gradle property, then environment variable, then the
tracked `app.properties`, then the default in `app/build.gradle.kts`.

| Parameter | `app.properties` |
|---|---|
| `APP_NAME` | see `app.properties` |
| `APP_ID` | see `app.properties` |
| `APP_URL` | see `app.properties`; if empty, About shows no link |
| `APP_VERSION_NAME` / `APP_VERSION_CODE` | not set (the release workflow sets them; defaults `0.1.0` / `1`) |

```bash
APP_NAME="My App" APP_ID=com.example.myapp make dev
```

`make dev` and `make install` set their own version: `<version>-<stamp>`, where the version is `APP_VERSION_NAME` or
else the latest release in `CHANGELOG.md`. The version code comes from the stamp, so `APP_VERSION_CODE` is ignored.

## Release signing

Create a keystore inside the container (kept out of git) and `keystore.properties`. Do this once: the commands refuse
to run if one of the two files exists.

```bash
env UID="$(id -u)" GID="$(id -g)" docker compose run --rm dev bash -c '
  set -e
  if [ -e release.jks ] || [ -e keystore.properties ]; then
    echo "release.jks or keystore.properties exists already. Nothing was changed." >&2; exit 1
  fi
  PW=$(head -c 24 /dev/urandom | base64 | tr -dc A-Za-z0-9 | head -c 24)
  keytool -genkeypair -keystore release.jks -alias release -keyalg RSA -keysize 4096 -validity 10000 \
    -dname "CN=Release" -storepass "$PW" -keypass "$PW"
  printf "storeFile=release.jks\nstorePassword=%s\nkeyAlias=release\nkeyPassword=%s\n" "$PW" "$PW" > keystore.properties'
```

Or pass `SIGNING_KEYSTORE`, `SIGNING_STORE_PASSWORD`, `SIGNING_KEY_ALIAS`, `SIGNING_KEY_PASSWORD` as environment
variables. A release build without signing details fails on purpose. Back up the keystore: losing it means you
cannot update an installed app.

## Releases

`.github/workflows/release.yml` tests, signs and builds the app on GitHub, publishes a GitHub Release and then the
[documentation](#documentation) of that version.

1. Add repository secrets: `SIGNING_KEYSTORE_BASE64` (`base64 -w0 release.jks`), `SIGNING_STORE_PASSWORD`,
   `SIGNING_KEY_ALIAS`, `SIGNING_KEY_PASSWORD`.
2. Move the `Unreleased` entries in `CHANGELOG.md` under a new `## [x.y.z] - date` heading.
3. Tag and push: `git tag v1.2.3 && git push origin v1.2.3`. Pre-release tags (`v1.2.3-rc.1`, `-beta.N`, `-alpha.N`)
   create a GitHub pre-release.

Release tags use `versionCode = major*1000000 + minor*10000 + patch*100 + stage` and `versionName` `1.2.3+<sha>`. The
stage is 1-29 for `alpha.1`-`alpha.29`, 31-59 for `beta.1`-`beta.29`, 61-98 for `rc.1`-`rc.38` and 99 for the release,
so each step can be installed over the one before. `minor` and `patch` go up to 99.
`make release` and a workflow started by hand take the latest release in `CHANGELOG.md` and its code, so their builds can
be installed over a published release. `tools/version-code.sh` computes the code.
