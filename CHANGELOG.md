# Changelog

All notable changes to this project are documented here.
The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the project uses
[Semantic Versioning](https://semver.org/). Add every user-visible change under `Unreleased`; the release
workflow publishes the matching section as the GitHub Release notes.

## [Unreleased]

## [0.1.0] - 2026-12-29

First release.

### Added
- Setup wizard that says what the app needs, connects it to Termux, installs the agent and checks every step.
- Agent that runs servers in Termux, restarts them after a crash and keeps them running when the app closes.
- Native servers: add, edit, start, stop, restart and remove them, with their status and log. They can also run inside a
  Linux distribution such as Debian, and examples fill in the form.
- Docker images: import files made with `docker save`, also with Share or Open with, download them from a public or
  private registry, or send them from a PC with `make push-image`.
- Docker Compose projects: choose or paste `compose.yaml` and `.env`, or get them from a Git repository, see what does
  not fit a phone, and run them with volumes, dependencies and restart rules. Text files can be edited in the app.
- Updates: import a newer image and roll back if needed, or get the newest version from Git without losing your changes.
  Saved data stays.
- TCP and UDP servers.
- Publish server: devices connect with two QR codes over the hotspot of the phone, a hotspot of the app or the same
  Wi-Fi, with a notification that stops it and warns if the server or the hotspot fails.
- Certificates for servers with HTTPS, from an authority of this phone that devices can install.
- Encrypted backups of a server with its files and saved data, to restore on this or another phone. Images are not in
  them.
- Bundles to share a Compose project with its image, without volumes. Passwords and secrets are left out, and the app
  warns about what it cannot leave out.
- Storage screen that shows what every server needs and cleans up what none needs.
- Battery, temperature and free memory with warnings, and the load of every server.
- The app talks to its agent only over TLS with a token, and logs hide passwords and secrets.
- Light and dark themes, a language selector and the licences of what the app carries.
- A user guide, published with every release, and a documentation site with search for every version.
