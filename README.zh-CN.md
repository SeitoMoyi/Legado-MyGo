<p align="center">
  <img src="assets/icon.png" alt="Legado MyGo" width="128" height="128">
</p>

<h1 align="center">Legado MyGo</h1>

<p align="center">
  <a href="README.md">English</a> | <b>简体中文</b>
</p>

<p align="center">
  <img alt="Android" src="https://img.shields.io/badge/Android-10%2B-3DDC84?logo=android&logoColor=white">
  <img alt="Linux" src="https://img.shields.io/badge/Linux-amd64-FCC624?logo=linux&logoColor=black">
  <img alt="Windows" src="https://img.shields.io/badge/Windows-amd64-0078D4?logo=windows&logoColor=white">
  <img alt="iOS" src="https://img.shields.io/badge/iOS-experimental-lightgrey?logo=apple&logoColor=white">
  <img alt="macOS" src="https://img.shields.io/badge/macOS-universal-000000?logo=apple&logoColor=white">
  <img alt="Go" src="https://img.shields.io/badge/Go-1.27-00ADD8?logo=go&logoColor=white">
  <a href="LICENSE"><img alt="License" src="https://img.shields.io/badge/License-GPL--3.0-blue"></a>
  <a href="https://github.com/SeitoMoyi/Legado-MyGo/actions/workflows/build.yml"><img alt="Build" src="https://github.com/SeitoMoyi/Legado-MyGo/actions/workflows/build.yml/badge.svg"></a>
</p>

用 Go 和 [MyGo](https://github.com/egoist/mygo) 界面框架写的小说阅读器，是安卓应用 [Legado（阅读）](https://github.com/CCSSNE/legado) 的重写版，书源规则和备份文件与安卓版通用。界面支持简体中文和 English。

**状态：** 版本 0.2.0。一期 21 项功能和界面与交互重设计已完成，并在 Linux 桌面、Android 16 模拟器和一台真实安卓（arm64）手机上验证过。Windows 和 macOS 的安装包由 CI 构建，作者尚未实际运行。CI 还会实验性地构建一个未签名的 iOS `.ipa`，没有测试过，网页相关功能多半不能用。二期 19 项已在 Android 16 模拟器和一台安卓 15 真机上用测试网站检查过，还没有在真实网站上用过。已完成、未测试和推迟的内容见 [docs/progress.md](docs/progress.md)。

## 下载

安卓、Linux、Windows、macOS 的安装包在 [Releases](https://github.com/SeitoMoyi/Legado-MyGo/releases) 页面。

## 功能

- **书源：** 运行 Legado 规则（CSS、XPath、JSONPath、正则、带 `java.*` 方法的 JavaScript），支持登录、人机验证、分组、批量操作、编辑、校验、规则订阅和调试页
- **找书：** 多书源搜索、发现页、整书与单章换源、换封面、书单导入
- **阅读：** 翻页或滚动、字体与间距、日夜主题、点击区域、替换净化、简繁转换、书签、字典、全书搜索、章节编辑、自动阅读、双页、背景图
- **本地书：** TXT（自定义目录规则、长章分割）、EPUB（含日文注音与插图，点击插图可放大）和无 DRM 的 MOBI/AZW3；也可从 ZIP、RAR 或 WebDAV 文件夹导入
- **离线：** 下载章节，无网络也能读；可导出 TXT 或 EPUB
- **语言：** 简体中文、English，或跟随系统，可在设置里实时切换
- **同步：** 通过 WebDAV 或文件备份与恢复，并与安卓版同步阅读进度
- **更新：** 有新版本时提醒，每天最多向 GitHub 查询一次，可关闭

与安卓版的差异见 [docs/differences.md](docs/differences.md)。

## 构建

需要 Go 1.27.5 或更新版本，以及 MyGo 命令。请固定这个版本，因为 `@latest` 会装到更旧的版本：

```sh
go install github.com/egoist/mygo/cmd/mygo@v1.0.0-beta.16
```

Linux 上隐藏网页需要 WebKitGTK 6.0。安卓构建需要 JDK 21、Android SDK 36 和 NDK 29。

```sh
mygo build -platform linux/amd64   -o dist .
mygo build -platform android/arm64 -o dist .   # 手机，Android 10 及以上
mygo build -platform android/amd64 -o dist .   # 模拟器
```

## 自动构建

`.github/workflows/build.yml` 在每次推送到 `main` 时先测试，再构建 Linux、Windows、macOS（universal）和 Android arm64；推送 `v*` 标签时，会把安装包发布到 GitHub Release；标签必须与 `mygo.json` 的版本一致，发布说明取自 `docs/releases/<标签>.md`。macOS 应用未签名。安卓发布包用项目固定的密钥签名（保存在仓库密钥 `ANDROID_KEYSTORE_BASE64` 中），新版本可以直接覆盖安装。0.1.0 用的是临时密钥，需要先在应用内备份、卸载一次，安装新版本后再恢复。没有该密钥的 fork 会使用临时密钥。iOS 的 `.ipa` 未签名，需要用侧载工具重新签名，而且没有测试过：网页抓取插件还没有 iOS 实现，网页登录和部分书源多半会失败。

## 运行与测试

```sh
go run .                                   # 桌面应用
LEGADO_DATA_DIR=/some/empty/dir go run .   # 使用独立数据目录，不动你自己的数据
go run ./cmd/legado                        # 命令行规则调试器，会打印帮助

go vet ./... && go test ./...
go test -race ./core/... ./app/ui
```

测试使用本地假网站，不需要联网。

| 环境变量 | 作用 |
|---|---|
| `LEGADO_DATA_DIR` | 把数据库和文件放在这个目录 |
| `LEGADO_SCREENSHOT` | 把窗口截图保存到这个路径 |
| `LEGADO_QUIT_AFTER_SHOT` | 截图后退出 |

## 目录

| 路径 | 内容 |
|---|---|
| `main.go`、`mygo.json` | 启动与打包 |
| `app/ui`、`app/typeset` | 界面；文字排版 |
| `core/` | 规则引擎、网络、存储、下载、备份，不依赖 MyGo |
| `platform/` | 隐藏网页、字体等因系统而异的部分 |
| `cmd/legado` | 命令行规则调试器 |
| `cmd/webfetch-e2e` | 在设备上测试隐藏网页的应用 |
| `assets/` | 应用图标（`icon.svg` 是 `icon.png` 的源文件） |
| `testdata/` | 示例书和书源，以及原版 Java 库的答案 |
| `locales/` | 简体中文与 English 界面文字目录（MyGo i18n） |
| `docs/` | 进展，以及与安卓版的差异 |

要改代码（手动或用 AI 助手）请先读 [AGENTS.md](AGENTS.md)。

## 许可

GPL-3.0。本项目参考的项目见 [NOTICE.md](NOTICE.md)。
