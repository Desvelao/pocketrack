package app.mobile.core

/** A server that is known to work, as a start for the form. Each one was installed and opened in Termux. */
enum class Example(val form: ServerForm) {
    WEBSITE(
        ServerForm(
            name = "Website", start = "exec darkhttpd site --port \"\$PORT\"", port = "8080", health = "/",
            install = "pkg install -y darkhttpd\nmkdir -p site\n" +
                "[ -e site/index.html ] || echo '<h1>It works!</h1>' > site/index.html",
        ),
    ),
    MUSIC(
        ServerForm(
            name = "Music", start = "exec navidrome --port \"\$PORT\" --datafolder data --musicfolder music", port = "4533", health = "/ping",
            install = "pkg install -y navidrome\nmkdir -p music data",
        ),
    ),
    GIT(
        ServerForm(
            name = "Git server", start = "exec forgejo web --port \"\$PORT\" --work-path \"\$PWD/data\"", port = "3000", health = "/",
            install = "pkg install -y forgejo\nmkdir -p data",
        ),
    ),
    DEBIAN(
        ServerForm(
            name = "Debian web server", start = "exec nginx", port = "8081", health = "/", distro = "debian:stable",
            install = "apt-get update\napt-get install -y --no-install-recommends nginx-light\nmkdir -p site\n" +
                "[ -e site/index.html ] || echo '<h1>Hello from Debian</h1>' > site/index.html\n" +
                "printf 'daemon off; user root; events {} http { include /etc/nginx/mime.types; access_log off; " +
                "server { listen 8081; root /srv/site; } }' > /etc/nginx/nginx.conf",
        ),
    ),
}
