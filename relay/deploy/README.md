# 部署中枢

把中枢 `nexus-relay` 装到用户自己的两台服务器上，一台主用，一台备用。两台都一直开着，各有自己的域名，互不相识；电脑同时连两台，手机先连主用，连不上就自己换备用，见老六项目的设计方案第 10 节。服务器要有 systemd、Nginx 和 Certbot。都在 WSL 里用 `relay/deploy/deploy.sh`。

服务器和域名写在 `deploy.sh` 指定的私有目录（`private`）下的 `server.conf`，不进仓库。两个域名不要在同一个主域名下，免得一起被拦：

```bash
main=<主用的 ssh 主机名>
main_domain=<主用的域名>
backup=<备用的 ssh 主机名>
backup_domain=<备用的域名>
```

命令后面写 `main` 或 `backup` 就只动那一台，不写就两台都动。

| 命令 | 作用 |
| --- | --- |
| `install [main\|backup]` | 编译当前提交，备份数据库，换上去；两台都换时先备用后主用。起不来就自动换回原来那版和原来的数据库。不碰 Nginx |
| `publish [main\|backup]` | 申请证书、加 Nginx 站点，对公网开放。只在第一次部署、换域名或改了 `nginx-*.conf` 后跑，域名要先指过去。没成功就把原来的 Nginx 配置放回去 |
| `rollback [main\|backup]` | 换回上一版，数据库见“换一版和换回来”。起不来就再换回来 |
| `rollback main\|backup <提交>` | 换回服务器上还留着的某一版，提交写 12 位。写错了会列出有哪些 |
| `remove [main\|backup]` | 停掉服务，拿掉 Nginx 的配置。数据库和程序留着 |
| `status` | 两台各自在不在运行、哪个提交、外面连不连得到 |
| `log main\|backup` | 一台的最近日志 |
| `add <名字> host [main\|backup]` | 登记电脑，每台中枢各登记一次，配对码是 `<名字>-main.pair` 和 `<名字>-backup.pair` |
| `list`、`revoke main\|backup <编号>` | 列出两台上的设备，编号各是各的；作废一台设备，约一秒内断开。手机在一台上作废，电脑连着时另一台也作废；电脑要两台各作废一次 |
| `admin-password [main\|backup]` | 给管理页 `https://<域名>/admin` 各生成新密码，存进 `server.conf` 旁边的 `admin-main.password` 和 `admin-backup.password`，不显示；以前的登录全部失效。没生成过密码时管理页一律回 404 |
| `admin-off [main\|backup]` | 关掉管理页，直到再生成密码 |

第一次用：`install`、`publish`、`admin-password`，再给电脑 `add <名字> host`，在电脑上对两个配对码各跑一次 `n2n-nexus-host relay pair < <文件>`，先主用。在电脑上运行 `n2n-nexus-host pair`，用手机扫码或输入短码。每台电脑分别登记，手机配对一次即可看到同一中枢上的其他电脑。中枢能看到转发的内容，配对设备可以调用 host 的工具，只给可信设备配对。

## 换一版和换回来

每次 `install` 和 `rollback` 都先停服务、备份数据库，再换程序。两版的数据库格式一样时，数据库原样留着用。格式不一样时：

- 换上新版：新版自己升级数据库。从格式 1（在老六仓库里的旧中枢）升到格式 2 时，只留管理员登录，清空设备登记、暂存和回执，电脑和手机都要重新配对。旧的 Host 和手机应用不会说新中枢的协议，要先换成新的。
- 换回旧版：旧版打不开新格式，所以把它自己最后那份备份放回去。旧的电脑和手机不用重新配对；电脑被新中枢拒绝过，最多五分钟后自己连回。换上新版以后新登记的设备在这份里没有。
- 再换上新版：用 `rollback`，或再 `install` 同一个提交，那一版的数据库也跟着回来。`install` 服务器上没有过的提交，是从正在用的那份数据库升级。

例如只在备用上换新版，再换回来：

```bash
relay/deploy/deploy.sh install backup
relay/deploy/deploy.sh publish backup   # nginx-*.conf 有变化时
relay/deploy/deploy.sh rollback backup
```

换上新版后又装过几个新提交，`rollback backup` 只回到上一个；要直接回旧版，写 `rollback backup <旧版的提交>`，它在 `install` 的输出里（`before it was …`）。换回来后 Nginx 不用动，新的配置旧中枢也能用。

## 服务器上有什么

- 程序：`/opt/nexus-relay/releases/<提交>`，`current` 和 `previous` 是链接。每一版带着自己的服务文件，换版本时一起换。
- 数据：`/var/lib/nexus-relay/relay.db`，每次 `install` 和 `rollback` 前备份到同目录的 `backups/<时间>`，留最近 5 份，另外每种数据库格式的最后一份一直留着。
- 服务：`nexus-relay.service`，用自己的用户 `nexus-relay`，只听 `127.0.0.1:27608`。
- Nginx：`sites-available/<域名>`。公网只开放 `/api/link?host=<编号>`、`/api/host`、`/api/pair`、`/admin` 和 `/app/`。
- Nginx 将 `/app/` 映射到 `/srv/nexus-app/`。中枢部署脚本不上传应用安装文件。
- 证书：各有一张，Certbot 签发，用机器上已有的定时任务续期。
- 域名：各一条 A 记录，仅 DNS。

## 一台坏了

不用做什么，手机和电脑用另一台。电脑关着时派的活只存在收下它的那台里，要等它修好。换服务器：改 `server.conf` 和域名，例如换的是备用，就 `install backup`、`publish backup`、`admin-password backup`、`add <名字> host backup`，再在电脑上配对；手机下次连上电脑时自己知道新地址。

恢复数据库：停掉服务，把 `relay.db`、`relay.db-wal` 和 `relay.db-shm` 一起挪开，拷回备份，再启动。备份以后登记的手机也会从另一台补上，登记的电脑要重新配对，备份以后作废的手机由电脑从另一台补上，作废的电脑要再作废一次。

服务器上还有别的服务，不要改它们的文件，也不要重启它们。
