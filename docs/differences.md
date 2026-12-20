# 与安卓版 Legado（CCSSNE/legado）的已知差异

本文档记录 `legado-mygo` 规则引擎与安卓版 Legado（`aa8819f383933923c4355801420e531aa80482f5`）之间有意为之或受运行环境限制的差异。

## 1. 安全与网络策略（有意调整）

- **HTTPS 坏证书默认拒绝**：安卓版全局信任所有自签名或过期证书；本项目默认校验证书，遇到不可信证书返回 `net.ErrCertificate`，可按书源单独设置 `allow_bad_cert` 放行。
- **跨站重定向不转发 Cookie**：重定向到不同主域名（registered domain）时，剥离请求头中的 `Cookie` 与 `Authorization`；安卓版会继续携带。
- **不支持 SOCKS4 代理**：仅支持 `http://` 和 `socks5://`，遇到 `socks4://` 返回明确错误。
- **登录凭据不入 SQLite**：`loginHeader` / `userInfo` 经由 `host.Secrets` 交由系统凭据库保管（无宿主机凭据库时仅存内存），不落盘到数据库 `cache` 表。
- **JS 文件操作限定在缓存目录**：`java.getFile` / `readFile` / `readTxtFile` / `deleteFile` 严格限制在 `Engine.CacheDir` 内，拒绝 `..` 与越界符号链接（抛出 `java.lang.SecurityException`），禁止删除根目录，单文件读取上限 64 MB；`CacheDir` 为空时直接拒绝。
- **设备标识 `java.androidId`**：首次运行时随机生成并持久化在 `settings` 表，不读取硬件/系统设备 ID。
- **Cookie 与源凭据头按书源注册域名隔离**：除 `cookie.*`、`java.getCookie` 显式读写限制在当前书源注册域名及其子域名外，书源发起的网络请求（`java.ajax`/`ajaxAll`/`connect`/`get`/`post`/`head`、`java.net.URL`、`Jsoup.connect`、跨站重定向以及隐藏 WebView 抓取）在访问其他域名时均禁用 CookieJar 携带与 `Set-Cookie` 持久化，且默认剥离从书源 `header`/`loginHeader` 继承的 `Cookie`/`Authorization`/`Proxy-Authorization` 凭据头（单次请求 `,{headers:{...}}` 显式指定的除外）。安卓端隐藏 WebView 插件串行执行任务并在每次导航前后清空进程级 `CookieManager`（同时禁用第三方 Cookie 与磁盘缓存），确保跨源主页面、子资源与 302 跳转均不会携带其他书源 Cookie。

### 登录

- **登录方式的判断**与安卓版一致：有 `loginUi` 用表单；否则 `loginUrl` 为网址时打开网页。额外支持只有登录脚本、没有 `loginUi` 的书源（安卓版会把脚本当网址打开）。
- **登录被拒会报错并还原**：登录脚本的最后一次请求返回 400/401/403/422 时，提示被拒绝，并恢复原来的登录信息；安卓版保存新填的信息，脚本不检查结果时显示“成功”。网站用 200 返回错误文字时无法识别。
- **登录网页从无 Cookie 状态打开**，关闭时清空，不带入也不留下其他书源的登录；安卓版使用应用全局的 Cookie。
- **点“完成登录”时会重新请求一次 `loginUrl`**：返回 401/403，或跳转（包括脚本跳转、meta refresh）到地址像登录页的网页时，提示尚未登录，由用户决定是否仍然保存。安卓版直接保存。
- **只保存书源所在主域名的 Cookie**：登录网页在别的主域名、且没有给书源域名留下 Cookie 时，无法登录该书源。
- **网页登录的 Cookie 存在数据库里，未加密**（安卓版相同）；表单登录的账号、密码和登录头存在系统凭据服务中。新建的数据目录与数据库文件仅本人可读写。
- **网页里要求新开的窗口在原页面打开**；依赖父窗口通信的第三方登录弹窗可能无法完成。安卓端登录网页不支持“信任证书”，自签名证书的网站打不开登录页。
- **安卓端登录网页打开期间，隐藏网页抓取会排队等待**，因为两者共用系统唯一的 Cookie 存储。

### 人机验证与外跳

- **同一时间只显示一个人机验证或外跳确认**；相同书源、地址的并发等待共用一次操作。等待用户最多 10 分钟，期间操作与脚本 CPU 计时暂停；超时或上下文取消会明确报错，不会无限等待。
- **后台预取和整架目录刷新不弹出人机验证**；一次搜索中用户取消某书源的验证后，该书源在本次搜索中不再弹窗，重新搜索后才恢复。
- **外跳只允许 `http`、`https`、`mailto` 和 `tel`**，明确拒绝 `file:`、`content:`、`javascript:`、`intent:` 等地址；安卓版会把更多地址交给系统 Intent 处理。
- **网页验证不会自动判断是否完成**，由用户点“完成”或“取消”；安卓版相同，但这里不会识别 Cloudflare 等站点的完成状态。

## 2. JavaScript 引擎与 Rhino 兼容（环境差异）

- **JS 运行时为 goja（纯 Go），非 Rhino（JVM）**：
  - 支持书源常用的 ES5/ES6+ 语法以及 `for each`、条件 `catch (e if cond)`、表达式闭包 `function(x) expr`、`toSource`、`String.prototype.quote` 等 Rhino 扩展。
  - **不支持 E4X**（JS 中直接书写 XML 字面量）：明确报错说明，不静默失败。
  - **Java 类替身按需覆盖**：已内置书源常用的 `java.lang.*`、`java.util.*`、`java.text.*`、`java.io.*`、`java.net.*`、`java.security.*`、`javax.crypto.*`、`android.util.Base64`、`org.jsoup.*` 等类。未实现的 Java 类在首次访问时强制写入调试日志（防止被书源 `try/catch` 吞掉），并在构造或调用时抛出包含完整类名的 `ClassNotFoundException`。
  - 禁止反射、进程执行、任意文件访问与 `System.exit`（`java.lang.Runtime`、`java.io.File` 构造、`Class.forName` 等均拒绝）。
- **脚本执行预算与 ReDoS 防护**：
  - 单次脚本 CPU 预算默认 15 秒（等待网络与 `Thread.sleep` 不计入），支持取消，死循环与无限递归会中断并恢复可用状态。
  - 正则引擎（`regexp2/v2`，供 `core/jre` 与 `goja` 共用）统一设置 1 秒匹配超时，防止灾难性回溯卡死。
- **内存缓存跨运行时隔离**：`cache.putMemory` 跨任务保存时会把 JS 对象/数组转为纯值拷贝，避免跨 `goja.Runtime` 共享对象。

## 3. 范围取舍（按已确认的一期/二期/砍掉清单）

- **不支持的书源类型**：音频（`1`）、图片/漫画（`2`）、下载类（`3`）书源可正常导入、存储并原样导出（含未知字段），但标记 `unsupported`，不参与搜索（`SearchableSources` 过滤），调用引擎方法返回 `source.ErrUnsupported`。
- **二期 JS 方法**：压缩包相关（`unzipFile`、`un7zFile`、`unrarFile`、`unArchiveFile`、`getTxtInFolder`、`getZip*`、`getRar*`、`get7z*`）与字体混淆（`queryTTF`、`queryBase64TTF`、`replaceFont`）方法已注册，调用时返回明确的“当前版本暂不支持”错误。
- **需宿主界面的方法**：`webView*`、`startBrowser*`、`getVerificationCode`、`openUrl` 通过 `core/host` 接口委托给外层平台；无宿主实现（如纯引擎测试或命令行）时返回包装 `host.ErrUnavailable` 的明确错误。
- **不实现的字段保留**：`exploreScreen`、`ruleReview`、`coverDecodeJs`、`imageDecode`、`payAction`、`downloadUrls` 及未知扩展字段导入时原样保留、导出时写回。

- **搜索翻页**：与安卓一样滑到底部才加载下一页，但各书源独立翻页，慢书源不拖住其他书源。某页出错时该书源停在原页，再次加载会重试；某书源返回的一页没有新书时视为到底（安卓只在返回空页时停止）。搜索页没有解析出书且状态码不是 2xx 时提示状态码。
- **发现分类错误与翻页**：安卓遇到发现分类脚本或规则错误时，会把 `ERROR:...` 当成一个分类项显示；本项目显示明确的错误和“重试”。发现结果的一页没有新增书籍时视为到底；某页出错时保留已有书籍并显示“重试”。
- **发现分类的 Flex 样式**：仅近似应用 `layout_flexBasisPercent` 和 `layout_wrapBefore`，用于百分比宽度和强制换行；不实现完整 Flexbox 的伸缩、对齐等语义。
- **发现结果列表**：与搜索共用书籍行，并在书名旁标记“已在书架”；当前不加载封面图片（封面解密属于二期）。
- **换源**：只按书名查找并显示作者，与安卓默认设置一致；先取到新书源目录再一次性替换书架上的书，失败则保留原书。阅读章节按章节名、章节序号对应，沿用安卓规则，但重名章节取最接近原位置的一个，并修正安卓在两边目录长度不同时查找范围的换算。
- **阅读时长**：只统计阅读页可见且应用处于前台、窗口聚焦时的有效时间；连续 5 分钟没有翻页、滚动、点击、按键或切换章节后暂停，系统挂起期间不计时。约每 30 秒以及离开阅读、切换书籍、进入后台和退出时保存；安卓版在翻页时累计墙钟间隔，不判断空闲、前台或系统挂起。
- **书源管理**：安卓手动排序使用拖拽；本项目改为“上移/下移/置顶/置底”菜单，并支持批量导出到剪贴板或保存为 JSON 文件。排序方式与方向、书源顺序和分组修改都会持久化。
- **点击区域**：默认九宫格与安卓一致（上中为上一页、正中为菜单、下中为下一页，旧版固定三栏的中栏全部是菜单）。仅列出当前已实现的操作：无、菜单、上一页、下一页、上一章、下一章、目录、切换替换净化、刷新本章；其中刷新本章使用本项目编号 `100`（安卓没有对应点击动作）。朗读、书签、正文编辑、搜索内容、同步等未实现动作不列出，已有存储值原样保留并提示当前版本不支持。
- **阅读字体**：支持默认、系统黑体、等宽和导入字体。导入的 TTF/OTF/TTC 会在校验后复制到用户数据目录的 `fonts` 下并持久化选择，不引用外部文件；坏文件或丢失的文件会回退默认字体并提示。字重只提供普通/加粗（安卓另有细体），字间距按 DIP 存储（安卓按 em 比例）。

## 4. 解析器细微差异与实现选型

- **本地 EPUB 解析**：经核查 `github.com/readium/go-toolkit`（v0.18.0）会引入大量云端与无关依赖（GCP Storage、AWS SDK、gRPC、OpenTelemetry、pdfcpu 等），不适合打包进移动端应用；因此 `core/local/epub.go` 直接使用 Go 标准库 `archive/zip`、`encoding/xml` 与已依赖的 `golang.org/x/net/html` 解析 EPUB 2（NCX）/ EPUB 3（NAV）及片段定位。本里程碑按确认方案只显示文字，插图位置以 `[插图]`（或 `[插图：alt]`）占位。
- **HTML 解析**：使用 `golang.org/x/net/html`（HTML5 算法）配合自写 jsoup 选择器，与 Java `jsoup` 在极少数畸形标签纠错（如隐式表格闭合边界）上可能存在轻微差异；常规选择器与 `testdata/oracle` 对照集全部一致。
- **XPath 与 JSONPath**：以 `testdata/oracle` 中原版 Java 库（JsoupXpath 2.5.3、Jayway JsonPath 2.9.0、jsoup 1.18.3）的实际运行结果为基准验证通过；若未来遇到未覆盖的极端语法再补充对照用例。
- **`concurrentRate` 并发限速**：对齐安卓 `ConcurrentRateLimiter.kt` 的窗口计数语义（详见 `core/net/limit.go`）。

## 5. 替换净化与简繁转换

- **超时处理**：替换规则超过设定时间后自动停用并提示，规则仍保存在数据库中；安卓版会继续等待并可能重启应用。
- **显示时处理**：章节缓存始终保存原始正文，替换净化和简繁转换只在显示时于后台执行；从缓存打开或修改规则后无需重新联网。
- **导出方式**：替换规则可保存为 JSON 文件，也可复制到剪贴板。
