# Docker 生产部署

## 启动

在服务器准备 `/opt/ezbookkeeping/{data,log,storage}`，确保目录可由 UID/GID `1000:1000` 写入，然后在项目目录执行：

```sh
mkdir -p /opt/ezbookkeeping/{data,log,storage}
chown -R 1000:1000 /opt/ezbookkeeping
export EBK_SECURITY_SECRET_KEY="$(openssl rand -hex 32)"
export EBK_HTTP_PORT=8100
docker compose up -d --build
```

容器固定监听 `8080`；对外端口按需在 compose 的 `ports` 中映射。生产配置应挂载自定义 `ezbookkeeping.ini`，并设置非空随机 `secret_key`，不要使用仓库内空值配置。

compose 使用必填变量 `EBK_SECURITY_SECRET_KEY` 注入密钥；未设置时 `docker compose config` 和启动都会失败。可用 `docker compose config` 先检查展开后的配置。

compose 默认将宿主机 `/opt/ezbookkeeping/data`、`/opt/ezbookkeeping/log`、`/opt/ezbookkeeping/storage` 挂载到容器；如需改目录，设置 `EBK_DATA_DIR`、`EBK_LOG_DIR`、`EBK_STORAGE_DIR`。

## 备份

SQLite 文件位于宿主机 `/opt/ezbookkeeping/data/ezbookkeeping.db`。备份前执行一致性检查，再使用 SQLite 在线备份：

```sh
sqlite3 /opt/ezbookkeeping/data/ezbookkeeping.db "PRAGMA integrity_check;"
sqlite3 /opt/ezbookkeeping/data/ezbookkeeping.db ".backup '/opt/ezbookkeeping/data/ezbookkeeping-$(date +%Y%m%d-%H%M%S).db'"
```

## 恢复

停止服务，将备份复制回数据目录并修正权限，再启动容器：

```sh
docker compose stop ezbookkeeping
cp /opt/ezbookkeeping/data/ezbookkeeping-YYYYMMDD-HHMMSS.db /opt/ezbookkeeping/data/ezbookkeeping.db
chown 1000:1000 /opt/ezbookkeeping/data/ezbookkeeping.db
docker compose up -d ezbookkeeping
docker compose ps
```

删除并重建容器不会删除上述 bind mount 数据；删除宿主机目录才会造成数据丢失。
