# Build an image for a phone

Phones need images for `linux/arm64`; a PC usually builds `linux/amd64`. This guide uses `my-app` as the example.

## 1. Build, check and save

```bash
cd ~/projects/my-app            # the folder with the Dockerfile
VERSION=0.1.0-phone.1

docker buildx build --platform linux/arm64 -t "my-app:$VERSION" --load .

docker image inspect "my-app:$VERSION" --format '{{.Os}}/{{.Architecture}}'   # must print linux/arm64

docker save "my-app:$VERSION" | gzip > ~/image.tar.gz
```

The tag of its own keeps other builds, such as `my-app:dev`, untouched.

Add `--target` and `--build-arg` if the `Dockerfile` needs them.

## 2. Copy it to the phone

With a USB cable and USB debugging: `adb push ~/image.tar.gz /sdcard/Download/`. Any other way to get the file into
Downloads works too.

In the app, open **Images → Import a file**, or share the file from a file manager. Several images can be in one file:
`docker save my-app:1 database:1 | gzip > images.tar.gz`. Use `docker save`; archives of `docker export` or
`buildx --output type=oci` are refused.

## Send it from the PC

In the app, **Images → Receive from a PC** shows a code that works once. On the PC, in this project:

```bash
make push-image FILE=~/image.tar.gz CODE=<code>
```

- With a cable: turn on USB debugging. `adb devices` on the PC must list the phone, because a container cannot see USB.
- Without a cable, and without adb on the PC: turn on **Wireless debugging** in the Developer options, and pair once with
  `env UID="$(id -u)" GID="$(id -g)" docker compose run --rm dev adb pair <address:port> <pairing code>`. Then add `PHONE=<address:port>` to the command, with
  the address on the main page of Wireless debugging.

With more than one device, set `ANDROID_SERIAL`. You still confirm the import on the phone.

## Settings that matter on a phone

There is no port mapping: every port that a server opens can be reached by every device on the hotspot, whatever
`ports:` says in the Compose file.

- Set private services, such as an administration panel, to listen on `127.0.0.1` only.
- Ports must be 1024 or higher.

## Problems

| Message | Solution |
|---|---|
| `exec format error` while building | A `RUN` line needs emulation: `docker run --privileged --rm tonistiigi/binfmt --install arm64` |
| It prints `linux/amd64` | `--platform linux/arm64` was missing |
| `multiple platforms feature is currently not supported` | Build one platform only, as above |
