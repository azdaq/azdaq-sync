# azdaq-sync — 艾斯达克同步程序

[艾斯达克 AZDAQ](https://www.azdaq.cn) 是玩家自发的魔兽世界拍卖行物价 K 线网站。
这个仓库是它**开源的同步部分**：读取游戏存档里的拍卖行扫描，上传到网站。

- `cmd/azdaq-sync/` 同步程序（Windows 图形版：窗口 + 右下角托盘，浏览器授权登录）
- `cmd/azdaq-import/` 同步程序（命令行，Windows / Mac；`-watch` 常驻自动上传）
- `gamedir/` 自动查找游戏的 WTF 文件夹
- `savedvars/` WoW SavedVariables（Lua 数据）解析器 + CBOR 解码，**只解析数据，不执行任何代码**
- `importer/` 艾斯达克插件 / Auctionator / DungeonsForever 存档 → 快照
- `uploader/` 上传客户端（不重复发送、服务器连不上自动重试、等文件写完再读）
- `model/` 快照格式和物品数据类型（网站服务器也用这一份）
- `release/` 发布版的签名与验证；`tools/relsign` 生成密钥、给发布版签名
- `tools/mkwinres` 生成 exe 的图标和文件信息（只用标准库）
- `tools/install-uploader-mac.sh` 把同步程序装成 Mac 后台服务

**它会做什么**：只读 `WTF/Account/<账号>/SavedVariables/` 下的 `AZDAQ.lua`、`Auctionator.lua`、`DungeonsForeverProf.lua`，
把物品价格、数量、扫描时间（以及插件读到的物品名称和鼠标提示）上传到你指定的网站。
角色 GUID 在本机先做单向哈希，**不读卖家名字、不读账号密码、不读其他任何文件**。

**下载**：Windows / Mac 可执行文件在网站“上传数据”页面，或本仓库的 Releases。上传口令在网站“上传数据”页面生成。

## 图形版（Windows）：`azdaq-sync.exe`

双击运行，右下角托盘出现金掌柜图标，同时打开一个小窗口：

- **登录不经手密码**：点“登录”会打开浏览器，在艾斯达克网站上核对验证码并授权；程序拿到的只是“上传口令”（只能上传扫描数据）。
- **自动上传**：游戏 `/reload` 或下线写入存档后，程序读取新的扫描并上传。关掉窗口后继续在托盘运行；托盘菜单可以打开窗口、立即同步、暂停、退出。
- **上传前可以先看**：窗口里“查看将要上传的内容”显示会上传几次扫描，以及一次扫描的原始内容。
- **角色编号**：用本机随机生成的密钥（保存在设置文件里）做单向哈希后上传，换一台电脑代号就不同，无法反推角色。
- **安装 / 更新游戏插件**：窗口里点“安装插件”，程序从网站下载当前版本的艾斯达克插件，核对校验值后放进游戏的 `Interface\AddOns\AZDAQ`；网站有新版时按钮变成“更新插件”。程序文件只在你点按钮时才写。
- **游戏内价格数据**（0.1.3 起，可在“设置”里关闭）：约每 30 分钟从网站下载你所在服务器最近 7 天的价格，写进 `Interface\AddOns\AZDAQ\Data.lua`，插件用它在鼠标提示里显示 24 小时涨幅和 7 天走势。文件内容由本程序用校验过的数字生成，不会把服务器发来的文字原样写入。需要 0.5.0 以上的插件。
- **更新程序自己**：网站有新版时窗口里出现“更新程序”，点了才更新（不会静默更新）。新版只从艾斯达克网站下载；
  每个发布版都用维护者的 Ed25519 私钥签名（私钥只在维护者的电脑上，不在服务器上），公钥编译在程序里。
  程序只安装“签名正确、且比当前版本新”的文件，所以即使下载服务器被人控制，也推送不了别的程序。详见 `release/`。
- **找游戏**：先自动找（常见安装位置 + 注册表里战网记录的安装路径）；找不到时在“设置”里点“选择 Wow.exe…”。
- **开机自动启动**（可选）：写入当前用户的启动项（注册表 `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`），取消勾选即删除。

实现方式：程序在本机 `127.0.0.1` 的随机端口上提供窗口页面（只接受带随机密钥的本机请求），
窗口由系统自带的 Microsoft Edge 以“应用模式”显示（没有 Edge 时用 Chrome 或默认浏览器）。
设置保存在 `%AppData%\AZDAQ\config.json`（只有当前用户可读）。

```bash
./tools/build-gui.sh        # 交叉编译出 dist/azdaq-sync.exe（纯 Go，Mac / Linux 上也能编）
go run ./cmd/azdaq-sync     # Mac / Linux 上调试：没有托盘，窗口在默认浏览器里打开
```

## 命令行版：`azdaq-import`

自己编译：

```bash
go build ./cmd/azdaq-import
go test ./...
```

需要 Go 1.24+。

## 用法

读取插件的 SavedVariables，转换成快照后上传到艾斯达克网站。**游戏里扫描拍卖行后要 `/reload` 或下线，存档才会写入磁盘。**

```bash
# 先看看：只解析、打印摘要，不上传
go run ./cmd/azdaq-import -wtf "/Applications/World of Warcraft/_forever_/WTF" -dry-run

# 上传
AZDAQ_UPLOAD_TOKEN=change-me go run ./cmd/azdaq-import -wtf ".../WTF" -server http://localhost:8080
```

| 参数 | 说明 |
|---|---|
| `-wtf` | WTF 文件夹、某个账号的 SavedVariables 文件夹，或单个 .lua 文件 |
| `-dry-run` | 只解析，不上传 |
| `-au-market` / `-au-faction` | Auctionator 只记录服务器名、不记录阵营，可以手动指定市场键和阵营（A/H/N） |
| `-tz` | 电脑所在时区，默认 8。Auctionator 按本地时间分天 |
| `-salt` | 角色 ID 哈希用的盐（默认取 `AZDAQ_OBSERVER_SALT`） |

| 来源 | 读取的内容 | 转换方式 |
|---|---|---|
| DungeonsForever (`DungeonsForeverProf.lua`) | `prof.auctionFullScans`：每个市场最新一次全量扫描（v4 格式），含挂单深度 | 一次扫描 = 一个快照；市场键 `rules:1:forever:<区域>:<规则>:<阵营>` → 市场 `forever:<区域>:<规则>` + 阵营；单价四舍五入到铜 |
| Auctionator (`Auctionator.lua`) | `AUCTIONATOR_PRICE_DATABASE`：每个服务器一段 CBOR（游戏崩溃时可能是普通 Lua 表），每个物品按天记录最高、最低价和数量 | 每个服务器每天 = 一个快照，时间取当地中午，价格取当天最低价；装备（`g:`/`gr:`）和宠物（`p:`）暂不导入 |

**隐私**：角色 GUID 在本机就换成加盐哈希，不读取卖家名；上传的只有物品 ID、价格、数量和扫描时间。

**已知限制**：DungeonsForever 每个市场只保留最新一次扫描，所以每次扫描后都要导入一次；Auctionator 当天的数据第一次导入后就固定了（同一天重复导入会被当作重复快照），最好第二天再导入前一天的数据。

解析器在 `savedvars/`（Lua 数据解析 + CBOR 解码，**只解析数据、不执行任何代码**），转换逻辑在 `importer/`，测试用的仿真存档在 `importer/testdata/WTF/`。

## 自动上传（`-watch`）

```bash
AZDAQ_UPLOAD_TOKEN=<token> go run ./cmd/azdaq-import -watch
```

一直运行，每 10 秒检查一次存档文件。**游戏 `/reload` 或下线写完文件后**（连续两次检查大小和修改时间都不变，才算写完，避免读到写了一半的文件）自动上传；已经上传过的快照不会重复发送；服务器连不上时下一轮自动重试。不加 `-wtf` 时自动在 `/Applications/World of Warcraft/_forever_/WTF`（Windows 是 `C:\Program Files (x86)\World of Warcraft\_forever_\WTF`）里找。默认上传到 `https://www.azdaq.cn`。

**Mac 开机自动运行**（后台服务，不需要开终端）：

```bash
AZDAQ_UPLOAD_TOKEN=<token> ./tools/install-uploader-mac.sh     # 安装 / 更新
tail -f ~/Library/Logs/azdaq-import.log                          # 看日志
./tools/install-uploader-mac.sh uninstall                        # 卸载
```

## 许可证

GPL-3.0，见 [LICENSE](LICENSE)。游戏数据和《魔兽世界》相关名称归暴雪娱乐所有；本项目与暴雪娱乐、网易无关。
