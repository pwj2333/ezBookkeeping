# Docker Quick Start

Run this single command on the Linux server. It publishes the service on port
`8100` and stores the SQLite database, logs, and uploaded files in named Docker
volumes (so replacing the container does not remove data):

```sh
docker rm -f ezbookkeeping 2>/dev/null || true; docker pull ghcr.io/pwj2333/ezbookkeeping:latest; docker volume create ezbookkeeping-data >/dev/null; docker volume create ezbookkeeping-log >/dev/null; docker volume create ezbookkeeping-storage >/dev/null; docker run -d --name ezbookkeeping -p 8100:8080 -v ezbookkeeping-data:/ezbookkeeping/data -v ezbookkeeping-log:/ezbookkeeping/log -v ezbookkeeping-storage:/ezbookkeeping/storage --restart unless-stopped ghcr.io/pwj2333/ezbookkeeping:latest
```

Open `http://SERVER_IP:8100/`. Check startup with:

```sh
docker ps --filter name=ezbookkeeping
docker logs --tail=100 ezbookkeeping
```

To update later, run the same command. The three named volumes are not deleted
by `docker rm` or `docker pull`.

The bundled configuration uses SQLite at
`/ezbookkeeping/data/ezbookkeeping.db`. Set a non-empty `secret_key` in a
custom configuration before exposing the service publicly; the default key is
only suitable for a temporary first launch.
