# Phone test

What only a real phone can prove. A PC with Wi-Fi is the second device. Note the phone model, the Android version and
everything that does not work. The parts can be done on different days, but A and B come first.

If a step fails, send its message, the **Log** of the server and the end of the agent's log. In Termux:
`tail -n 40 ~/<app-name>/agent/agent.log`.

## Before

`make dev` puts the APK into `dist/`. Copy these to the Download folder of the phone:

- the newest APK in `dist/`
- the image of a test server for `linux/arm64`, made with `docker save` (see [Build an image](build_image.md)). It has one
  service with a web page and a health path, and saves data in `/data`. For part C it has a second port that only listens
  on `127.0.0.1`, such as an administration panel; for part D it can serve HTTPS with `cert.pem` and `key.pem` from
  `/data/config/tls`
- `compose.yaml` with this text; `image` must be the name inside the image file. Change the
  ports, variables and health path to those of the test server:

```yaml
services:
  web:
    image: my-app:0.1.0-phone.1
    ports: ["8080:8080"]
    environment:
      TZ: Europe/Madrid
      ADMIN_HOST: 127.0.0.1 # other devices must not reach the panel
    volumes: ["data:/data"]
    restart: unless-stopped
volumes:
  data:
x-phone-host:
  health: /health
```

## A. Setup

1. Install Termux from F-Droid and open it once. Install the APK, open the app and follow the setup.
    - [x] All seven steps pass.
2. Leave the phone alone for ten minutes with the screen off.
    - [ ] The agent still answers.
3. **Status → Let sleep**, then **Keep awake**, and look at the notification of Termux each time.
    - [ ] "wake lock held" goes away and comes back.
4. **Status → Turn off**, wait ten minutes with the screen off, then **Turn on**.
    - [ ] Termux has no notification while off, and the servers that were on run again afterwards.
5. Start a server, **Status → Stop the agent**, wait ten minutes with the screen off.
    - [ ] The server still answers, and no agent was started, also after opening the app.
    - [ ] **Start the agent**: the server shows as running, and **Stop** ends it.

## B. The test server

1. **Images → Install Docker support → Install**, then **Import a file** with the image.
2. **Servers → Add a server → Compose → Choose compose.yaml → Check → Save**, then **Start only on this phone**.
    - [x] It gets **Running and healthy**, and **Open in browser** shows its page.
3. Save some data in the server. In the settings of Android, force Termux to stop. Open the app and wake the agent.
    - [x] The server starts by itself and the data is still there.

## C. The PC joins

1. **Publish server → Phone hotspot**, with the name and password of the hotspot. Connect the PC to it.
    - [x] The PC opens the address that is shown below the QR code.
    - [ ] `curl -m 5 http://<address>:8081` fails: the private port is not reachable.
2. Again with **Same Wi-Fi**, and with **App hotspot** if the PC finds it.
    - [x] Works, or note what Android said.
3. While you publish a server, stop and remove it. Then publish another one.
    - [ ] The notification goes away by itself, and the other server can be published.

## D. HTTPS

1. Stop the server. In **Edit files**, add this to `x-phone-host` in `compose.yaml`:

    ```yaml
      join: "https://{host_ip}:8080"
      tls: volumes/data/config/tls
    ```

    and turn on HTTPS in the settings of the test server, with `tls/cert.pem` and `tls/key.pem`.

2. Publish the server again.
    - [x] The PC opens the server after accepting the warning.
    - [ ] After **Share certificate** and installing it on the PC, there is no warning.

## E. Newer builds

You need a second file with a **different build**. On the PC, `Config` must not be the same in both:
`tar -xzOf image.tar.gz manifest.json`.

1. Leave the server **running**: a stopped one just takes the new build at its next start. Import the second file. If its name
    is not the one in `compose.yaml`, tap **Use the name ...**.
    - [x] The app says that it replaces the build of the server.
    - [x] After **Import**, **Replace and restart** appears, and the data is still there afterwards.
2. **Images → Roll back**, then **Replace and restart**.
    - [x] The older build runs.
3. Import the same file once more.
    - [x] The app says that this build is already on the phone.
4. **Images → Receive from a PC**, and run the command on the PC (see [Build an image](build_image.md)).
    - [ ] The image arrives and waits for **Import**.

## F. Backup and bundle

Log in from a private browser window, so that data kept by the browser does not hide the result.

1. Save entry **A** in the test server. In the server: **Save and share → Make a backup**, with a password. Save the file.
    - [x] The server stops for the backup and gets **Running and healthy** again by itself.
2. Save entry **B**. **Stop** the server. **Images → Import a file** with the backup, enter the password, turn on
    **Replace the server on this phone** and tap **Replace the server**. Then start it: a restored server is asleep.
    - [x] Entry A is there, and entry B does not exist.
3. Stop the server, and in **Edit files** add `TEST_PASSWORD=hello123` to `.env`. Tap **Make a bundle**.
    - [x] The app says that `TEST_PASSWORD` is left out, and that volumes are not in the bundle.
4. Import the bundle with another name, and start it while the first server is stopped: both use the same port.
    - [x] The new server has no saved data.
    - [ ] If part D was done: the app warns that the server answers with http, and **Open in browser** still works. After
      turning on HTTPS in the new server and a restart, the warning is gone.

## G. Extras

- [ ] In Termux, `~/<app-name>/manage.sh status` answers, and `uninstall` removes the folder.
- [ ] **Download from a registry**: `redis:7-alpine` arrives. This proves that the agent finds servers on the internet.
- [ ] **Add a server → Git** with a repository that has a `compose.yaml`.
- [ ] **Start from an example → Debian web server** starts and shows its page.
- [ ] **Settings → Storage** shows sizes, and cleaning up does not touch saved data.
- [ ] The Servers screen shows battery and temperature.

## H. One hour

Publish the server, turn the screen of the phone off and use it from the PC for an hour.

- [ ] The server answered the whole time. Note the battery used and the temperature.
