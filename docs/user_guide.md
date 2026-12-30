# User guide

This app runs servers on an Android phone, and lets devices nearby connect with QR codes. The servers run
in [Termux](https://termux.dev), without root. Installing and updating the app is in the
[README](../README.md#install-the-app).

## What you need

- A phone with a 64-bit ARM processor (almost every phone of the last years) and Android 8 or later.
- Termux from [F-Droid](https://f-droid.org/packages/com.termux/) or from its GitHub releases, not from Google Play.
- Internet for some steps only: getting Termux, installing programs, Docker support and downloads. Publishing a server needs none.
- Free space. The app keeps 300 MB free, and Docker images often need much more.
- A charger, for long use.

## First setup

![The setup, at the step that lets the app talk to Termux](images/setup.png)

Open the app and follow the seven steps. Each one checks itself: after doing something outside the app, come back and tap
**I did it, check again**.

1. **Install Termux**, then open it once and wait until it is ready.
2. **Let this app talk to Termux**: tap **Allow**. If Android does not ask, open the settings of this app, then
   Permissions, Additional permissions.
3. **Let Termux listen**: the app copies one line. In Termux, touch and hold the screen, tap Paste and press Enter.
4. **Install the agent**, the small program in Termux that looks after the servers.
5. **Remove battery limits** of Termux, or Android stops your servers when the screen is off.
6. **Allow child processes**. On Android 14 and later this is a switch in the Developer options. Android 12 and 13 need
   one command from a PC with adb, which the app shows.
7. **Run a test server**.

**Settings → Setup** runs the steps again at any time.

## Status

The **Status** tab shows each thing that servers need, and has a button to check or redo it:

- **Power**: **Turn off** when you do not use your servers, to save the battery. It stops publishing, every server and
  the agent, and releases the wake lock. The app then does not start Termux by itself. **Turn on** starts the agent and
  the servers that were on. Termux can stay open if you have a terminal in it.
- **Agent**: its version, how long it has run and the free space. **Wake the agent** starts one that does not answer.
  **Install again** replaces it with the one of the app; your servers keep running. **Stop the agent** ends it alone:
  servers that are on go on, and Termux takes the wake lock so that Android does not end them. Nothing restarts a server
  that fails, and the app cannot show or control them until you press **Start the agent**. Do not release the wake lock
  from the notification of Termux meanwhile.
- **Wake lock**: **Keep awake** stops the phone from sleeping, so that servers go on with the screen off. **Let sleep**
  releases it, which saves battery, but Android may then pause your servers. Android does not let apps check the lock:
  the notification of Termux shows "wake lock held". The agent takes it again each time it starts, unless
  you turn on **Settings → Remember "Let sleep"**: then it starts without the lock until you press **Keep awake**. While Android limits the battery use of Termux,
  Termux may ask to run in the background when it takes the lock.
- **Termux, permission, commands, battery limits and child processes**: the steps of the setup, one by one. Android does
  not let apps check the child processes, so the app only remembers that you confirmed them.
- **Test server**: starts a small server, checks that it answers and removes it.
- **Docker support**: whether it is installed. It is only needed for Docker images.

![Settings, with setup, storage, agent, theme and language](images/settings.png)

## Add a server

![The form to add a server, with a name, a start command and a port](images/add-server.png)

**Servers → Add a server** has four ways:

- **Fill in**: a name, the command that starts it and its port (1024 to 65535, not 7070). **Start from an example** fills
  the form with a server that is known to work. Choose **UDP** for a server that only speaks UDP.
- **Paste text**: the same settings as YAML, as in the [README](../README.md#add-a-server).
- **Compose**: for Docker images, see below.
- **Git**: the address of a public repository that has a `compose.yaml`.

A server is a program that can read your other files in Termux. Only add what you trust.

## Run a Docker Compose project

1. **Images → Install** Docker support. This needs internet once.
2. Get the image onto the phone, in one of these ways:
    - **Import a file** made with `docker save` for `linux/arm64` ([how to build one](build_image.md)). Sharing the file
      to this app from another app does the same.
    - **Download from a registry**.
    - **Receive from a PC**, with the code that the app shows.
3. **Servers → Add a server → Compose**: choose `compose.yaml` and, if there is one, `.env`. Tap **Check**, read what it
   says, then **Save**. What **Must be fixed** keeps the server from starting.

Phones have no port mapping: the port in the container is the real one, and everybody on the network can reach it.

## Publish a server

![A published server: the QR code and address that open it](images/publish.png)

Open the server and tap **Publish server**, then choose how other devices connect:

- **Phone hotspot**: turn it on in the settings of Android and type its name and password in the app once.
- **App hotspot**: the app turns one on. Android chooses its name and password.
- **Same Wi-Fi**: every device is in the network of the phone already.

On each device, scan **1. Join the Wi-Fi** and then **2. Open the server**. If it says that the network has no internet,
choose to stay connected.

For a server with HTTPS, the browser warns because the certificate comes from your phone. You can go on, or install on the
device the certificate that **Share certificate** sends.

**Stop publishing** turns off the hotspot of the app, and the server too if publishing started it. A notification shows that
you are publishing, and a second one with sound says if something is wrong.

## What the states mean

![The list of servers: one asleep, one running and healthy](images/servers.png)

| State | Meaning | What to do |
|---|---|---|
| Asleep | Not running | Start it |
| Installing | Prepares the server, the first time and after changes. It can take minutes | Wait, or read the log |
| Waiting for another service | A service that it needs is not ready | Wait |
| Starting | Runs, but has not answered yet | Wait |
| Running and healthy | Ready | |
| Running, but not answering | The program runs and its port does not answer | Read the log, check the port |
| Crashed, will start again | It ended and is started again, at most 8 times in a row | Read the log |
| Could not start | The app gave up | Read the message and the log, then start it again |
| Done | A service that did its work and ended | |

## Change and update

![A running server, with its buttons, address and log](images/server-detail.png)

- **Edit settings** or **Edit files** appear when the server is stopped. Changes count from the next start.
  The editors colour YAML, `.env`, shell, Dockerfile, JSON and `.conf`, `.cfg`, `.ini`, `.toml` or `.properties`
  files. Other files, and texts over 16 KB, are shown plain.
- A newer build: import an image with the same name, then **Replace and restart**. **Images → Roll back** goes back to the
  older build, but data that the newer one changed stays changed.
- A project from Git: **Get the newest version**. Your `.env`, saved data and the files that you changed stay.

## Back up, restore and share

- **Make a backup** saves one server with its settings and saved data, encrypted with your password. **Without the
  password nobody can open it.** Images are not in it: keep the files that you imported them from. Copy the backup off the
  phone.
- A native server with a folder of its own only saves the folders named in `data`. The app says so before the backup.
- To restore, **Images → Import a file**, also on another phone.
- **Make a bundle** gives a Compose project and its image to other people, without volumes and passwords. Read what the
  app lists before you share it.

## Storage

**Settings → Storage** shows what each server needs and removes images and containers that no server uses. **Remove
server** deletes its settings, log and saved data for good.

## The files in Termux

The agent, your servers and their data are in a folder in the home of Termux that is named after the app, in lowercase
and with `-` for spaces. It is written `~/<app-name>` here. In Termux, `~/<app-name>/manage.sh` manages it:

| Command | What it does |
|---|---|
| `manage.sh status` | Says whether the agent runs, with its version, uptime and free space |
| `manage.sh logs` | Shows the end of the log of the agent |
| `manage.sh stop` | Stops all servers and the agent, and lets the phone sleep |
| `manage.sh uninstall` | Deletes everything in the folder, after you type `yes` |
| `manage.sh uninstall --keep-data` | Removes the agent, and keeps servers, images and data |

The app starts the agent again when you open it.

The app keeps Docker images and containers in a folder of its own. To look at them with udocker in Termux, name that
folder:

```bash
UDOCKER_DIR=~/<app-name>/udocker udocker ps
```

Without `UDOCKER_DIR`, udocker uses another folder, `~/.udocker` by default, and may try to download its tools again.
Remove images and containers from the app, not by hand.

**Coming from version 0.1.0:** its files are in `~/phone-server-host`. Make backups before you update. The new version
stops the servers there and leaves the files: restore your backups, then delete the folder if you no longer need it.

## Uninstall

Removing the app does not remove anything in Termux: the agent and your servers stay, and can go on running. To remove
everything, do these steps in order.

1. Make [backups](#back-up-restore-and-share) of what you want to keep, and copy them off the phone.
2. Uninstall the app in Android.
3. In Termux, run the script and type `yes`. **This deletes all servers, images, certificates and saved data, and cannot
   be undone.**

    ```bash
    ~/<app-name>/manage.sh uninstall
    ```

What can be left, to remove if you want:

- The folder `~/phone-server-host` of version 0.1.0.
- Programs that the app installed for Docker images, Git and distributions, if nothing else of yours uses them:
  `pkg uninstall udocker proot-distro python git`.
- Programs that the install commands of your servers added, and server folders that you set with `dir` outside
  the folder of the app.
- The line `allow-external-apps=true` in `~/.termux/termux.properties`.
- The settings changed during setup: the battery limits of Termux and the child processes. On Android 12 and 13, from a
  PC: `adb shell settings delete global settings_enable_monitor_phantom_procs`.

Uninstalling Termux instead removes everything inside it, including files that have nothing to do with this app.

## Problems

| Problem | What helps |
|---|---|
| Something from the setup stopped working | Open the **Status** tab: it says what, and has a button for it |
| The agent does not answer | Tap **Wake the agent**. If it fails, open Termux once, then try again |
| Another program answers where the agent should be | Another app uses port 7070. Remove it or stop it, then wake the agent |
| Servers are gone after the phone restarted | Open this app once: it starts the agent, and the servers that ran come back |
| Servers stop when the screen is off | Check steps 5 and 6 of the setup |
| A port is in use | Stop the other server, or change the port |
| Other devices do not find the app hotspot | Scan its QR code, or use the phone hotspot |
| The browser does not open the server | Check that the device is in the right Wi-Fi, try another address that the app lists, and see that the server listens on all addresses, not only on `127.0.0.1` |
| An image is refused | It has to be made with `docker save` for `linux/arm64` |
| Installing fails | Check the internet and the free space, and read the log |

## Privacy

The app has no accounts, advertising or analytics, and sends nothing to its authors.

**What stays on the phone:** the name and password of hotspots that you type or choose, and the secret that the app and
the agent share (in the app); your servers with their settings, logs and saved data, registry accounts and the
certificates (in Termux). Logs can hold names and addresses of users. Removing a server deletes its data and log, and
removing the app does not remove what is in Termux (see [Uninstall](#uninstall)).

**What goes over the internet, only when you ask for it or install something:** image registries, Git servers, Linux
distributions and the package mirrors of Termux see the address of your connection and what you ask for. Downloading from
a registry uses Google's name server (8.8.8.8) if Termux has none set.

**What connected devices see:** they connect to your server directly, and it sees what a server on a network sees. Backups and
bundles that you give away contain what the app lists before you save them.

## Report a problem

Open an issue in the repository where you got the app. Add the model of the phone, the Android version, the version of
the app (bottom of **Settings**), the message, and the log of the server. The end of the log of the agent is in Termux:
`tail -n 40 ~/<app-name>/agent/agent.log`. `~/<app-name>/agent/agent status` says whether it runs, with its
version, uptime and free space. Read what you send: logs can have names and addresses in them.
