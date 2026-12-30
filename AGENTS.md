# AGENTS.md

Guidance for AI coding agents working in this repository. `README.md` is for humans.

## What this is

A native Android app (Kotlin, Jetpack Compose, Material 3) that manages servers on the phone, and the Go agent that
runs them inside Termux.

The app is generic: it manages any server. Do not word the UI, docs or test data for one kind of server or its users.

## Hard constraints (do not break)

1. **Docker-only toolchain.** Never ask the user to install Java, Gradle, Android Studio or SDK packages on the
   host. Every build, test and `adb` command runs through `docker compose run --rm dev ...` (or `make`).
2. **Name only in `app.properties`.** The app name, id and URL are build parameters kept in the tracked
   `app.properties`. Do not hard-code the name in code, resources or docs: read it from `R.string.app_name` /
   `BuildConfig`. Internal names stay neutral (`App`, `app.mobile`, `android-dev`).
3. **Native only.** No cross-platform frameworks, no WebView.
4. Do not commit secrets: `release.jks` and `keystore.properties` are git-ignored. Check `git status` before
   committing, and never `git add -A` blindly.
5. **Changelog.** Every user-visible change adds a line under `[Unreleased]` in `CHANGELOG.md`. CI
   (`.github/workflows/release.yml`) builds on GitHub's runner, not in Docker; the Docker-only rule is about the
   user's host. When a release is tagged, its entries move from `[Unreleased]` to a `## [x.y.z] - date` heading
   and `[Unreleased]` starts empty.

## Commands

```bash
make image      # once, and after Dockerfile changes
make check      # the standard check: agent tests (also end to end), unit tests and lint
make docs       # documentation site, strict (make docs-serve to browse it); needed after editing Markdown
make agent      # agent binaries into agent/dist/assets, which the app packs (dev, install and release do it)
make dev        # debug APK in dist/<app>-<version>-<yyyymmddhhmm>.apk (versionName `<version>-YYYYMMDDHHmm`, versionCode `yyMMddHH`)
make install    # needs a device/emulator
make release    # needs signing (README)
```

`RUN`, `AGENT_RUN` and `DOCS_RUN` default to the Docker wrappers; CI sets `RUN= AGENT_RUN="cd agent &&" DOCS_RUN=`
so both use the same commands. Keep the Makefile and the workflow in sync.

A change is done when tests pass, `lint` reports **0 errors**, and the release build still builds. Do not chain
`git commit` after a check with `&&` through a pipe or `grep`: a failed build can still let the commit run.

## Layout

```
core/             pure Kotlin/JVM, no Android dependencies, domain rules, JUnit tests
app/              Android application (namespace app.mobile)
  src/main/kotlin/app/mobile/
    agent/        HTTP client and installer of the agent
    hosting/      hotspot, address of the phone and the foreground service
    termux/       RUN_COMMAND bridge to Termux
    data/         DataStore settings
    ui/           one package per screen, common/ and theme/
agent/            Go agent: internal/{manifest,compose,images,certs,runtime,supervisor,store,logs,api,backup,git,packages}
                  testdata/udocker stands in for udocker in e2e.sh
tools/            push-image.sh, for make push-image; docs/ builds and publishes the documentation site
docs/             phone_test.md is what a real phone has to prove; mkdocs.yml lists the pages of the site
```

Keep domain logic in `core` and out of the UI. All randomness and time go through injected
dependencies so tests are deterministic.

## Agent

- It listens only on `127.0.0.1:7070` and every request needs the token. Never make the address configurable.
- It only speaks TLS, with a certificate of its own (`agent cert`) that the app learns from the result of the install
  command and pins. Never send the app's requests in plain text: any app can take the port while the agent is down.
- `supervisor.Tick` is the only thing that moves servers forward. Clock, probe and runtime are injected; the tests use
  `runtime.Fake` and never sleep.
- Servers write to their log file themselves and have a session of their own, so they survive the agent. A new agent
  adopts them by process id and start time.
- A server has units: one process for a native server, one per service for a Compose project. A container is
  `udocker run` as an ordinary process, so everything about processes counts for it too.
- Containers have no network of their own: `ports:` maps nothing, and the port in the container is the real one.
- udocker 1.3.17 only loads the OCI layout of `docker save`, refuses a name that exists, and reports success when it loaded
  nothing. `internal/images` rewrites archives to that layout with a name made from the digest, and checks the result.
- Commands from the app do not have the `LD_PRELOAD` of a Termux login. `environment` in `main.go` adds it; without it
  udocker and scripts with `#!/usr/bin/env` fail on a phone, but not in a Termux container.
- PostgreSQL hung in proot's shared memory emulation in a test container. It is not tried on a phone.
- Volumes are filled from the image only while they do not exist: do not create them earlier (`Supervisor.certify`).
- Lock order: the supervisor asks the image manager while it holds its lock, never the other way round.
- Android kills apps for some system calls. The phone build is `GOOS=android`; the emulator build is `GOOS=linux`,
  where `exec.LookPath` is fatal: use `findProgram`. `os.Root.Chmod` is fatal too: open the file and use `File.Chmod`. Tests
  on a PC do not notice: try new kinds of file access on an emulator.
- The agent must stay the foreground command of its `RUN_COMMAND`, or Termux stops and Android kills everything.
- An image that lost its name to a newer build keeps it in `Was`, for the roll back.
- `Supervisor.Hold` keeps a server stopped while its files are read. `Supervisor.Adopt` puts a folder in place of a server.
- A bundle must never have secrets, and a push code must never do more than one upload. Both have tests; keep them.
- Install packages of Termux with `packages.Script`: mirrors are often broken.
- App and agent share the JSON in `core/.../AgentModels.kt`, `Transfers.kt` and `Images.kt`, and in `agent/internal/supervisor` (`Info`)
  and `images` (`View`). Change both. `state.json` has a version: keep reading the older ones.

## Conventions
- **Storage:** the app keeps only small values, in DataStore (`data/AppSettings.kt`). It has no database; the servers
  and their state belong to the agent.
- **Dependency injection:** Hilt. `App` is `@HiltAndroidApp` and `MainActivity` is `@AndroidEntryPoint`; add
  `@HiltViewModel` view models and `@Module`s as the app grows.
- **App standards:** Settings inputs, language selector, theme selector and the version/About modal follow
  `docs/app_standards.md`.
- **UI text** lives in string resources. The app name comes from `R.string.app_name`, never hard-coded.
- **Accessibility:** touch targets at least 48dp, `contentDescription` on icon-only controls, and never colour as
  the only cue.

## Gotchas

- AGP 9 has built-in Kotlin: do not apply `org.jetbrains.kotlin.android`. `compileSdk` and `targetSdk` are 37;
  `minSdk` is 26.
- The launcher icon folder must stay `mipmap-anydpi-v26`. Lint suggests `mipmap-anydpi`, but that breaks the build.
- Paint the background behind the system bars (the root `Surface` fills the window; only content is inset),
  otherwise the light theme shows dark bars.
- No Android version lets an app choose whether its own hotspot is hidden. Its band needs API 36, its name and password
  36.1. The hotspot in the settings of Android cannot be read, so the user types it.
- Emulators: Android 10 has a working app hotspot, Android 16 refuses it (reason 2).
- The release APK has only the ARM64 agent. Emulators need a debug build.
- The debug and release builds use different signatures: uninstall one before installing the other.
- A released keystore cannot be regenerated. Never delete or overwrite `release.jks`.
- The documentation site reads Markdown more strictly than GitHub: indent what is nested in a list item (lists, code
  blocks) by 4 spaces, or it is flattened without any warning.

## App parameters

`APP_NAME`, `APP_ID`, `APP_URL`, `APP_VERSION_NAME`, `APP_VERSION_CODE` come from, in order: a `-P` Gradle property,
an environment variable, the tracked `app.properties` (holds `APP_NAME`, `APP_ID`, `APP_URL` only; the versions are
set by the release workflow, and by `make dev` / `make install` for debug builds), then the default in
`app/build.gradle.kts`. Signing uses `SIGNING_KEYSTORE`,
`SIGNING_STORE_PASSWORD`, `SIGNING_KEY_ALIAS`, `SIGNING_KEY_PASSWORD` or `keystore.properties`.
