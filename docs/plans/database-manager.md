# NoOne 数据库管理功能实施方案

状态：设计方案，尚未实现。本文用于指导实现与验收，当前生效行为以 [子系统设计参考](../subsystems/README.md) 为准。

适用范围：NoOne 站点工作台与 MCP 工具的数据库管理能力，覆盖五种目标运行时（Java、PHP、.NET、Node.js、Classic ASP）。Java 运行时重点适配 MySQL、PostgreSQL、Oracle、达梦 DM、GaussDB/openGauss、SQLite、人大金仓 KingbaseES，并兼容 SQL Server 与 MariaDB 等协议相近数据库。

## 1. 调研结论

### 1.1 Godzilla V4.15 数据库管理实现

调研对象为 `Godzilla-V4.15.jar` 反编译产物中的 `core/ui/component/ShellDatabasePanel.java`、`core/ui/component/model/DbInfo.java`、`core/ui/component/dialog/ShellDatabaseSetting.java`、`core/ui/config/DatabaseSql.java`、`core/shell/GDatabaseResult.java`、`shells/payloads/java/JavaAShell.java`、`shells/payloads/php/PhpShell.java`、`shells/payloads/csharp/CSharpShell.java`、`shells/payloads/asp/AspShell.java`、`shells/plugins/java/EnumDatabaseConn.java` 与 `shells/plugins/php/assets/ntunnel_*.php`。

#### 1.1.1 历史配置模型与旧界面局限

Godzilla V4.15 采用早期 Swing 桌面布局（`ShellDatabasePanel`、`DataTree`、`DataView`、`ShellDatabaseSetting`、`ChooseDatabase`），将连接、数据库、表混排在单一三级树中，依赖树节点右键菜单管理连接、顶部 `select`/`update` 下拉框切换执行类型，并在单块画布内固定堆叠 SQL 文本框与结果表。该 Swing 布局层级深、浏览表数据时半屏被 SQL 文本框占用、缺少行内编辑与非模态上下文检视，NoOne 前端界面不沿用该形态；仅保留其历史连接字段语义核对（如 `DbInfo` 中的 `databaseCharset`、Oracle SID/Service Name 与自定义连接串覆盖），用于确保配置模型覆盖目标场景。

`DatabaseSql` 的模板体现早期实现的方言处理方式：

| 类型 | 库列表 | 表列表 | 预览查询 |
| --- | --- | --- | --- |
| mysql | `SHOW DATABASES` | ``SHOW TABLES FROM `{db}` `` | ``SELECT * FROM `{db}`.`{table}` LIMIT 0,10`` |
| sqlserver | `SELECT name FROM master..sysdatabases` | `SELECT name FROM [{db}]..sysobjects WHERE xtype='U'` | `SELECT TOP 10 * FROM [{db}].dbo.[{table}]` |
| oracle | `SELECT USERNAME FROM ALL_USERS ORDER BY 1` | `SELECT TABLE_NAME FROM all_tables WHERE OWNER='{db}'` | `SELECT * FROM "{db}"."{table}" where rownum<=10` |
| postgresql | `SELECT datname FROM pg_database where datistemplate='f'` | 查询 `information_schema.tables` 且排除 `pg_catalog`、`information_schema` | `SELECT * FROM "{table}" limit 10` |
| sqlite | `SELECT 'main'` | `select tbl_name from sqlite_master where type='table' order by tbl_name` | ``SELECT * FROM `{table}` `` |

#### 1.1.2 五语言远端执行链路

| 语言 | 协议字段与执行方式 | 驱动矩阵与限制 |
| --- | --- | --- |
| Java | `JavaAShell.execSql` 向载荷传递 `dbUsername`、`dbPassword`、`dbCharset`、`jdbcURL`、`dbDriver`、`execType`、`execSql`，解析 `Parameter` 结构返回 `GDatabaseResult`；Oracle `sys` 用户由拼接 `username + " as sysdba"` 登录 | `ALL_DATABASE_TYPE` 覆盖 MySQL、Oracle、SQL Server、PostgreSQL、SQLite、custom；URL 生成器内置 MySQL `useSSL=false&serverTimezone=UTC&zeroDateTimeBehavior=convertToNull&noDatetimeStringSync=true`、Oracle thin SID/Service、SQL Server、PostgreSQL、SQLite；内置 `mysql.jar`（Connector/J 5.x）、`ojdbc5.jar`、`sqljdbc41.jar` 以及 SQLite JDBC 类 |
| PHP | `PhpShell.execSql` 按后端分派 `mysqli_exec`、`mysql_exec`、`mysqliEx_exec`、`pg_execEx`、`sqlsrv_exec`、`mssql_exec`、`oci_exec`、`ora_exec`、`sqlite_exec`、`pdoExec`、`odbcExec`，结果经 `g_serialize` 序列化 | `mysql` 支持 mysql/mysqli/pdo/odbc/pdo_odbc，`oracle` 支持 oci8/pdo/odbc/pdo_odbc，`sqlserver` 支持 sqlsrv/mssql/pdo/odbc/pdo_odbc，`postgresql` 支持 native/pdo/odbc/pdo_odbc，`sqlite` 支持 sqlite3/pdo/odbc/pdo_odbc；缺少扩展返回 `no extension`；无统一类型元数据与分页 |
| C# | `CSharpShell` 生成 ADO.NET 连接串并下发 `dbType/dbUsername/dbPassword/dbCharset/connectString/dbDriver/execType/execSql` | 覆盖 SQL Server、MySQL、PostgreSQL、Oracle、SQLite；Oracle `sys` 追加 `DBA Privilege=SYSDBA;`；载荷 `payload.dll` 不在主 Jar 源码中 |
| Classic ASP | `payload.asp` 使用 `ADODB.Connection` 与 `conn.Execute`；文本协议以 `ok\n` 开头，每行 Base64 加 Tab；空值输出 `null`，字节数组输出 `Byte Array[]` | 连接串模板覆盖 MySQL ODBC、OraOLEDB、PostgreSQL ODBC、SQL Server ODBC、SQLite3 ODBC；非 SELECT 返回 `Query OK, N rows affected` 文本；结果全部缓冲为文本 |
| 连接枚举插件 | `EnumDatabaseConn` 下发 `ShellDriver.classs`，通过内嵌 Base64 的 `sqlDriver.CustomDriver` 反射 `defineClass`（包含 Java 9+ `Class.module` 的 Unsafe 绕过），枚举 JDBC 连接与 Spring `WebApplicationContextUtils` 下的 `DataSource` Bean | 适合作为目标机凭据发现能力，不承担通用数据库客户端职责；依赖高危反射绕过，不进入 NoOne 业务插件路径 |

#### 1.1.3 Java 执行实现的缺陷

反编译的 `payload.getConnection` 与 `payload.execSql` 暴露了以下问题，NoOne 方案逐项修正：

| 问题 | Godzilla 表现 | NoOne 方案对应处理 |
| --- | --- | --- |
| 驱动加载不完整 | 未传 `dbDriver` 时仅预加载 SQL Server、Oracle、MySQL、PostgreSQL 驱动，SQLite 驱动只在显式指定时加载；`DriverManager` 私有字段 `rivers` 反射遍历包装 Driver | 目标 `URLClassLoader` 直接 `Driver.connect`；按引擎候选类与 `META-INF/services/java.sql.Driver` 解析；支持显式驱动路径与运行时类路径 |
| 空值与文本混淆 | `ResultSet.getObject` 返回 `null` 时写入字符串 `"NULL"`，与真实文本 `'NULL'` 无法区分 | 结果 JSON 使用 `null` 表示 SQL NULL；文本值保持字符串，并附带列类型元数据 |
| 列名丢失 | 使用 `ResultSetMetaData.getColumnName` 读取列名，SQL 别名被丢弃 | 同时读取 `getColumnLabel` 与 `getColumnName`，结果列保存 `name`、`label` 与来源表信息 |
| 成功信息进入错误字段 | 更新路径把 `"Query OK, N rows affected"` 写入 `errMsg` 字段 | 显式 `kind=update` 与 `affected_rows`；`error_code`、`error_message` 只承载失败 |
| 资源与超时缺失 | 只读取 `getObject().toString()`；无行数上限、分页、查询超时、流式读取；异常路径缺少 `finally` 关闭；不支持多结果集、事务与取消 | 统一关闭路径、行数与字节预算、游标分页、`Statement.setQueryTimeout`、会话级超时、事务与取消动作 |
| 类型精度与二进制 | 所有对象 `toString()`，`byte[]` 转 Base64，CLOB/BLOB/数组/几何类型依赖驱动默认字符串 | 按 JDBC 类型分派读取；二进制独立编码；大字段有界截断并提供长度与截断标记；大整数与小数保持十进制文本 |
| 驱动陈旧与体积 | 内置 2015 年 Connector/J 5.x、2014 年 ojdbc5、2018 年 sqljdbc41，无法覆盖新版本服务端认证与 JDK 类版本 | 驱动不嵌入插件；目标机驱动路径与运行时类路径优先；提供驱动 JAR 检测与版本兼容错误分类 |

此外，Godzilla 的 `ntunnel_mysql.php`、`ntunnel_pgsql.php`、`ntunnel_sqlite.php` 实现了 Navicat HTTP Tunnel 的二进制分块协议（`GetLongBinary`、`GetShortBinary`、`GetBlock`、`EchoResultSetHeader`、`EchoFieldsHeader`、`EchoData`、`q[]` 查询列表），证明“Web 服务端代理数据库协议”可以通过 HTTP 承载。该协议与数据库客户端二进制协议紧耦合，迁移到 NoOne 时需要重新设计为 NTLV 结构化载荷，并处理 262 KiB 插件载荷上限与 1 MiB 帧上限。

### 1.2 现代数据库客户端与运维工具参考

| 工具 | 形态与架构 | 界面实现要点 | 对 NoOne 的参考价值 |
| --- | --- | --- | --- |
| TablePlus | 原生现代数据库客户端，多引擎统一架构 | 顶部连接与库/模式切换器配合左侧扁平对象栏；主画布将“表数据/结构标签页”与“SQL 查询控制台标签页”并列解耦；表浏览提供胶囊式条件过滤、原位单元格编辑与 Staged Changes 批量审阅（支持预览生成 SQL 后一键 `⌘S` 原子提交）；右侧可折叠非模态行记录与键值检视栏；`⌘P` 全局快速跳转表与查询 | 核心交互基准：解耦表浏览与 SQL 编辑器、扁平对象导航、原位编辑加变更暂存审阅条、右侧停靠检视栏与键盘优先跳转 |
| Supabase Studio / Drizzle Studio | 现代 Web 数据工作台（React + 高密度虚拟表格） | 表头内联字段语义类型微标与主外键标记；`Data` / `Structure` / `DDL` 紧凑分段切换；结构化 Filter / Sort 胶囊栏免手写 SQL 浏览数据；JSON/二进制单元格在侧边面板树形渲染与预览；空状态直接提供创建与发现引导 | Web 端高密度数据网格视觉层级、结构化筛选胶囊条、类型微标与侧边 JSON/二进制负载检视体验 |
| DataGrip New UI / CloudBeaver | 现代 IDE / Web 数据库工作台 | 极简顶栏集成会话事务模式与内联提交/回滚动作；SQL 编辑器实时高亮当前光标命中的单条待执行语句范围，支持多语句多结果页签对比；集中式驱动检测与缺失修复 | 编辑器当前语句范围指示、紧凑内联事务控制、驱动版本兼容诊断与一键上传修复闭环 |
| Adminer / phpMyAdmin | PHP Web 数据库管理工具 | 按数据库方言能力动态裁剪功能入口；多格式导入导出选项（CSV、JSON、SQL `INSERT`、DDL） | 方言能力矩阵裁剪与多格式导出参数设计 |
| 宝塔面板 / 1Panel | 服务器运维工作台 | 宝塔围绕本机安装的数据库服务生命周期管理；1Panel 将数据库纳入统一运维侧栏与持久化任务历史 | 明确边界：NoOne 从目标 Web 运行时反向连接目标主机可达的数据库，界面复用 NoOne 统一视口锁定工作台、离线缓存回放与跨工具联动 |
| Navicat HTTP Tunnel | Web 服务器部署隧道脚本，经 HTTP 代理数据库流量 | Godzilla 内置三份 PHP 隧道脚本印证了“经目标 Web 端点访问内网数据库”的通路形态 | NoOne 使用认证加密 NNEP/2.0 与结构化插件协议承载数据库动作 |

综合结论：前端摒弃传统 Swing 左右死板三级树与“上半屏常驻 SQL 框 + 弹窗改单行”的旧模式，采用**“顶部紧凑上下文栏（连接/库模式切换 + 内联会话状态 + `⌘P` 快速跳转）+ 左侧扁平对象/查询簿侧栏 + 多标签页主画布（独立表数据浏览标签页与 SQL 控制台标签页并列，支持胶囊筛选与原位编辑暂存审阅）+ 右侧可折叠非模态上下文检视栏”**的现代三栏工作台；后端把方言知识集中在控制面，把驱动适配下沉到五语言插件，按运行时探测能力动态启用界面操作。

### 1.3 驱动与连接资料结论

| 对象 | 已核实的官方信息 | 设计采用方式 |
| --- | --- | --- |
| MySQL Connector/J | 驱动类 `com.mysql.cj.jdbc.Driver`；JDBC URL 形如 `jdbc:mysql://host[:port]/database[?properties]`，`user`/`password` 可经 URL、Properties 或 `DriverManager.getConnection(url,user,password)` 传递；未指定用户名时回退操作系统用户名；`connectTimeout`、`socketTimeout`、`autoReconnect` 默认 `0`/`0`/`false`，`allowPublicKeyRetrieval` 默认 `false`；8.0.13 起 `sslMode` 默认 `PREFERRED`，取值 `DISABLED`、`PREFERRED`、`REQUIRED`、`VERIFY_CA`、`VERIFY_IDENTITY`，旧属性 `useSSL`/`requireSSL`/`verifyServerCertificate` 可转换到 `sslMode` | URL 不嵌入密码，凭据经 Properties 传递；默认 `sslMode=PREFERRED`；仅在用户显式配置时设置 `allowPublicKeyRetrieval=true`；兼容 5.1 旧驱动时改用旧属性集合 |
| PostgreSQL JDBC | 驱动类 `org.postgresql.Driver`；URL `jdbc:postgresql://host:port/database`；参数含 `user`、`password`、`connectTimeout`（默认 10 秒）、`socketTimeout`、`loginTimeout`、`currentSchema`、`ApplicationName`、`sslmode`（`disable`/`allow`/`prefer`/`require`/`verify-ca`/`verify-full`）、`defaultRowFetchSize`、`readOnly` 等；URL 参数与 Properties 同时存在时 Properties 优先 | 连接参数统一放入 Properties；`currentSchema` 与 `ApplicationName` 明确赋值；服务端设置 `statement_timeout`；SSL 模式直接透传 |
| Oracle JDBC | Thin URL 支持 `jdbc:oracle:thin:@//host:port/service_name` 与旧式 SID `jdbc:oracle:thin:@host:port:SID`；Easy Connect Plus 支持 `tcps`、多主机及 `?connect_timeout=...&retry_count=...`；SYSDBA/SYSOPER 使用连接属性 `internal_logon`，仅 `sys` 用户可用，远程 SYSDBA 需要密码文件与 `remote_login_passwordfile=exclusive`；文档提及 `oracle.jdbc.ReadTimeout` 属性与 `defaultRowPrefetch`、`remarksReporting` | 以连接属性 `internal_logon=sysdba` 替代用户名拼接；SID 与 Service Name 明确二选一；驱动类优先从驱动服务声明解析，候选为 `oracle.jdbc.OracleDriver`、`oracle.jdbc.driver.OracleDriver` |
| 达梦 DM | 驱动类 `dm.jdbc.driver.DmDriver`；URL 支持 `jdbc:dm://host:port?prop=value` 与 `jdbc:dm://?host=...&port=...` 两种形式，默认主机 `localhost`、端口 `5236`，不设置主机时不能设置端口，属性名区分大小写；驱动 JAR 按 JDK 提供 `DmJdbcDriver6.jar`、`DmJdbcDriver7.jar`、`DmJdbcDriver8.jar`、`DmJdbcDriver11.jar`，旧版命名 `DmJdbcDriver16/17/18.jar`；JDK 与驱动不匹配时报告 `driver dm.jdbc.driver.DmDriver is not sequoia compliant`；示例属性含 `resultSetType`、`compatibleMode` | 字符集、超时、Schema 等通过 Properties 或 URL 属性透传；驱动按 JDK 选择并由驱动检测动作报告类版本；元数据优先探测 Oracle 兼容数据字典，失败回退通用目录查询 |
| openGauss | JDBC 仓库说明包名自 2.0.1 后由 `org.postgresql` 改为 `org.opengauss`，URL 前缀由 `jdbc:postgresql://` 改为 `jdbc:opengauss://`；产物为 `opengauss-jdbc-${version}.jar` 与 `postgresql.jar`；Maven 坐标 `org.opengauss:opengauss-jdbc`，3.1.0 起同时提供 `org.postgresql` 与 `org.opengauss` 包，版本后缀 `x.0.0-og` 对应新包名；编译推荐 JDK 1.8；示例 `pg_hba.conf` 使用 `sha256` 认证 | 候选驱动类按包迁移为 `org.opengauss.Driver`，同时保留 `org.postgresql.Driver` 旧驱动路径；优先使用目标驱动 JAR 的 `META-INF/services/java.sql.Driver`；新驱动配合 `jdbc:opengauss://`，旧驱动配合 `jdbc:postgresql://` |
| 华为 GaussDB | 集中式 GaussDB、GaussDB(DWS) 与 GaussDB(for MySQL)/TaurusDB 分属不同驱动与协议族；公开文档入口未提供稳定的单一 JDBC 类名页面 | 拆分引擎类型 `gaussdb`（华为 GaussDB，候选驱动 `com.huawei.gaussdb.jdbc.Driver`、`com.huawei.gauss200.jdbc.Driver`）、`gaussdb_mysql`（MySQL 协议）；驱动类与 URL 前缀从驱动 JAR 服务声明解析，配置页提供显式覆盖字段与检测结果 |
| SQLite JDBC | 项目为 `xerial/sqlite-jdbc`，README 说明原生库在加载时解压到临时目录；`USAGE.md` 说明默认使用 `java.io.tmpdir`，可用 JVM 属性 `org.sqlite.tmpdir` 修改；URL 支持 `jdbc:sqlite:sample.db?journal_mode=WAL&busy_timeout=5000`、`jdbc:sqlite::memory:`、`:resource:`；内存库与临时库存在专用 URL；加密需要外部 `pragma key` 原生库实现；扩展加载默认关闭 | URL 使用目标机绝对路径或显式 `urlOverride`；连接后执行 `PRAGMA busy_timeout`；`java.io.tmpdir` 不可写导致原生库加载失败时映射 `driver_native_load_failed`；扩展加载保持关闭 |
| KingbaseES V8 | 驱动类 `com.kingbase8.Driver`；Maven `cn.com.kingbase:kingbase8`；驱动包 `kingbase8-8.6.0.jar`（JDK 1.8）、`kingbase8-8.6.0.jre7.jar`（JDK 1.7）、`kingbase8-8.6.0.jre6.jar`（JDK 1.6）；URL `jdbc:kingbase8://host:port/database?params`，默认端口 `54321`，属性含 `currentSchema`、`connectTimeout`（默认 10 秒）、`socketTimeout`（默认 0）、`loginTimeout`、`cancelSignalTimeout`（默认 10 秒）、`clientEncoding`、`ApplicationName`、`initParams`、`options`、`sslmode`；使用 sm3/scram-sm3/sm4 需 `org.bouncycastle:bcprov-jdk18on:1.80`；URL 中 `% ? & /` 需要转义或改由 Properties 传参 | 参数统一走 Properties；同目录多 JAR 加载以支持 BouncyCastle 依赖；驱动候选含旧版 `com.kingbase.Driver` 与 `jdbc:kingbase://`；元数据先探测 `information_schema`/`pg_catalog`，再探测 Oracle 兼容视图 |
| Node.js `node:sqlite` | 模块首次加入 Node.js v22.5.0，v22.13.0/v23.4.0 起无需 `--experimental-sqlite`，当前为 Release Candidate，需 `node:sqlite` 导入 | 基线插件运行在 Node 16+ 时不能依赖该模块；SQLite 访问统一走目标机 `sqlite3` CLI 后端 |
| SQLite CLI | 帮助信息包含 `.mode quote`（按 SQL 字面量输出 CSV 行）、`-json`、`.timeout MS`、`-cmd COMMAND` | Node 插件 SQLite 后端用 `.mode quote` 解析 NULL、字符串、数值与 `X'..'` BLOB，并设置 `.timeout` 控制锁等待 |

## 2. 目标、约束与边界

### 2.1 功能目标

1. 站点工作台提供现代多标签数据库工作台：连接切换与目标机端点自动发现、扁平库/模式对象导航、`⌘P` 快速跳转、表数据全高网格（含可视化筛选胶囊、原位单元格编辑与变更暂存审阅提交）、独立 SQL 查询控制台（含当前语句高亮与多结果对比）、右侧非模态检视栏（行键值卡片、JSON/标记树、二进制预览与驱动诊断上传）、查询簿（收藏与历史）及后台导出任务。
2. 新增业务内置插件 `db.manager`，同一套动作协议覆盖五种运行时；控制面集中维护 SQL 方言、连接串构造、能力探测流程与结果协议。
3. Java 运行时完整覆盖 MySQL、PostgreSQL、Oracle、达梦 DM、GaussDB/openGauss、SQLite、KingbaseES，驱动从目标机 JAR/类路径加载，兼容不同 JDK 与服务端版本。
4. 提供控制面 WebAPI、MCP 工具与站点级作用域、SQLite 持久化、离线缓存回放，并遵守仓库新增内置插件的完整集成闭环。
5. 所有凭据、连接串、SQL、结果与导出文件遵循 NoOne Full-Visibility / No-Redaction 政策：明文写入本地 SQLite、明文展示、明文进入 API/MCP 响应、活动审计、查询历史与导出产物；密码输入框使用 `type="text"`；不实现掩码、占位符替换、密码框、剪贴板自动清除或外部密钥库隔离。

### 2.2 现有系统约束

以下约束来自当前代码与子系统文档，方案中的协议、体积、测试与前端改动以此为准：

| 约束 | 当前值 | 方案影响 |
| --- | --- | --- |
| 插件载荷上限 | 连接器单插件 `MAX_PAYLOAD_BYTES = 262144` | `db.manager` 各语言产物必须小于 256 KiB；驱动与第三方库不嵌入插件 |
| NNEP 帧上限 | 明文帧上限 1 MiB，响应超过上限连接器返回 `payload_too_large` 或 `result_too_large` | 单次插件结果 JSON 控制在 512 KiB 以内，超限前停止取行并提供游标或翻页 |
| 插件元信息与大结果 | Java/.NET/PHP/Node.js 对超过 512 字节的载荷可使用 Gzip 并标记 `z="g"`；Classic ASP 无内置 Gzip | 结果 JSON 超过 512 字节且压缩后更小时启用 Gzip 并附带原始长度 `sz`；Classic ASP 保持 `z=""` 明文结果并在预算内截断 |
| 非请求体流量模板上限 | `CarrierHeader`/`CarrierCookie`/`CarrierQuery` 编码后单帧上限 `traffic.MaxNonBodyCarrierBytes = 4096` 字节（明文载荷约 2–2.8 KiB） | 未升级持久流且站点使用非 Body `TrafficProfile` 时，控制面发包前预检上行编码体积并将下行 `bb` 动态钳制在载体明文预算内（如 1.5–2 KiB）；超限请求或导出任务提前返回 `payload_exceeds_carrier_limit` |
| 持久流 `StreamID = 0` 模型 | Java `NoOneMuxEngine.muxFeed` 与 .NET `NoOneMuxEngine.FeedMux` 在流接收线程内同步执行 `StreamID = 0` 单次调用 | HTTP/HTTPS 站点的数据库查询、变更与 `cancel` 调用显式设置 `PluginExecRequest{ForceUnary: true}`，走独立 HTTP Unary 容器工作线程以避免阻塞 `MuxSession` 保活并确保 `cancel` 并发抵达；原生 `ws://`/`wss://`（`java_raw_ws`）无独立 HTTP 通道，控制面将 `capabilities.cancel` 置为 `false` |
| 插件缓存与多实例 | 每 Worker 16 个插件、2 MiB 上限，LRU 淘汰调用 `close`；单站点最多追踪 32 个 Worker 实例 | 数据库会话与游标绑定目标 Worker 的 `(EndpointID, BootInstanceID)`；`close` 释放全部连接与驱动引用；Worker 漂移触发 `worker_affinity_lost`，禁止在活动事务或游标期间静默重建会话 |
| 插件超时 | 默认 5 秒，最大 30 秒；`PluginExecRequest.TimeoutMS` | 长查询通过分段取行与导出任务完成；单次调用超过 30 秒返回 `exec_timeout`，远程语句依赖服务端超时与取消动作 |
| Java 单类与 ABI 约束 | 恰好 1 个顶层类，禁止内部类、匿名类、合成类与 Lambda；基线 `java5-universal` 字节码主版本 49，禁用 `java.nio.file.*`、`java.util.Base64`、`java.time.*`、`StandardCharsets`、`java.util.stream.*` | `DbManagerPlugin` 以 Java 5 语法实现 `public boolean equals(Object obj)` 入口（`"exec"`/`"close"` 恒返回 `true`，避免触发连接器 `Hashtable` 旧版回退）；`javaclass.RandomizeClassName` 随机化类名 |
| PHP 基线 | `php53-universal` 兼容 PHP 5.3–8.x，禁用短数组与高版本语法；基线经 `php -l` 校验；APCu/APC 只缓存插件代码 | 数据库扩展按目标环境探测，不执行动态 `dl()`；请求级连接，原子事务通过单次批量 `exec` 表达 |
| .NET 基线 | `net35-universal` 面向 .NET Framework 3.5 / Mono / C# 3.0；`net8-*` 特化使用 Core 运行时 | 通过 `System.Data.Common` 与反射加载目标机 ADO.NET Provider，零第三方 NuGet 编译依赖 |
| Node.js 基线与沙箱 | `node16-universal` 零第三方依赖；需同步在 `NoOneConnector.js`（`ALLOWED_MODS`）与 `arch_test.go`（`allowedBuiltins`）放行内置 `tls` 模块 | MySQL/PostgreSQL 协议用 `net`/`tls`/`crypto` 实现（对旧驻留连接器捕获 `require('tls')` 异常并在启用 SSL 时返回 `tls_failed`）；SQLite 与可选 CLI 用 `child_process`；异步执行经 `pluginExecAsync` 等待 |
| Classic ASP 基线与 ABI | 严格 ES3 JScript，由 `new Function("action", "ctx", src)` 编译为函数体执行，嵌套 NTLV Map 键均带 `"k_"` 前缀 | 顶层按 `action` 分支并 `return true`，读取嵌套 Map 子字段统一附加 `"k_"` 前缀；通过 ADO 与 OLEDB/ODBC Provider 访问数据库，请求内同步执行 |
| 存储 Schema 与单连接约束 | 当前 `store.SchemaVersion = 11`，工作区 SQLite 固定 `MaxOpenConnections = 1`，升级前生成备份并只读校验 | 升至 Schema 12、补齐外键级联置空/删除与备份恢复；导出进度采用内存实时状态加定时/状态跃迁节流落盘，避免高频占用单连接写锁 |
| 新增内置插件闭环 | 资产变体、`build-assets.sh` 双编译路径、`capability_registry`、`ListSitePlugins`、WebAPI 开窗白名单与全路由探针、MCP 工具/作用域/静态 AST 护栏、`tests/interop`、五语言全量插件矩阵、E2E 工作流归属、子系统文档与方案归档 | 全部纳入实施清单与验收命令 |

### 2.3 能力边界

- 访问路径：操作员通过 NoOne 控制面连接到已部署站点，站点连接器在目标 Web 运行时内加载 `db.manager`，由目标主机发起数据库连接。数据库主机、端口与驱动环境均以目标主机视角解释。
- 连接配置归属站点，保存在 NoOne 本地 SQLite；多个站点各自维护配置，工作区导出包含全部明文配置。
- MCP 工具只引用已保存的站点连接配置，不提供临时主机/端口连接参数；连接配置的新建、修改、删除由 WebAPI 会话入口完成。
- 站点运行时决定可用后端：例如 Classic ASP 只会使用目标 IIS 上已安装的 OLE DB/ODBC Provider；Node.js 对 MySQL/PostgreSQL 提供内置协议实现，对 DM、Oracle、Kingbase、GaussDB 等依赖目标机 CLI 或返回能力不可用错误。
- 用户能够执行任意 SQL，包括 DDL、DML、存储过程与事务控制；只读限制应用于 MCP 只读工具与用户显式开启的只读会话，管理界面默认允许完整写操作。

## 3. 总体架构

```mermaid
flowchart LR
  UI["React 站点工作台 database 标签页"] --> API["WebAPI /api/sites/{id}/database/*"]
  MCP["MCP 工具 db_list_connections / db_inspect / db_query / db_execute"] --> SVC["app.Service 数据库业务方法"]
  API --> SVC
  SVC --> STORE["SQLite Schema 12: 连接配置 / 历史 / 收藏 / 导出任务"]
  SVC --> GOV2["internal/dbmanager: 方言 / 连接构造 / 结果编解码 / 会话 / 分类器 / 导出任务"]
  GOV2 --> SESSION["session.EndpointSession.InvokePlugin"]
  SESSION --> CONN["目标连接器 NNEP/2.0 插件管理"]
  CONN --> P1["Java db.manager"]
  CONN --> P2["PHP db.manager"]
  CONN --> P3[".NET db.manager"]
  CONN --> P4["Node.js db.manager"]
  CONN --> P5["Classic ASP db.manager"]
  P1 --> DB1["JDBC 驱动 JAR / 目标类路径 -> 数据库"]
  P2 --> DB2["mysqli / PDO / pgsql / oci8 / sqlsrv / sqlite3 / ODBC"]
  P3 --> DB3["ADO.NET Provider / ODBC"]
  P4 --> DB4["MySQL/PostgreSQL Wire / sqlite3 CLI / 目标 CLI"]
  P5 --> DB5["ADODB + OLEDB / ODBC Provider"]
```

### 3.1 控制面与插件的职责划分

| 层 | 责任 | 不承担的责任 |
| --- | --- | --- |
| Go 控制面 `internal/dbmanager` | 连接配置校验与持久化；按引擎与运行时构造连接规格、JDBC URL、ADO.NET/ODBC 连接串、Properties；集中维护全部 SQL 方言模板（分页、标识符引用、系统目录查询、DDL 拼装、结构化行变更参数化 SQL 与占位符生成）；SQL 词法分析、语句拆分与读写分类；能力探测编排与缓存；载体预算预检、结果 JSON 解码、单元格类型归一化与 Gzip 解压；绑定 Worker 身份的会话与游标映射；导出任务调度与产物写入 | 不直接加载数据库驱动，不发起数据库网络连接 |
| 五语言插件 `db.manager` | 接收连接规格；加载/选择驱动后端；建立连接、预编译控制面下发的 SQL 并按序绑定类型化参数 `p`、校验影响行数断言；驱动级取消、超时、事务、游标、批量操作；提供驱动原生元数据 API 回退（`meta_fallback`）；读取结果集与 LOB，将返回值归一化为协议单元格；生成结果 JSON 并执行页内字节预算 | 不维护引擎方言目录 SQL 模板，不拼装标识符转义或行变更 SQL，不做跨请求导出任务管理，不保存站点配置 |
| 前端与 MCP | 承载多标签数据库工作台（扁平对象与查询簿侧栏、表数据全高网格与原位编辑暂存审阅、独立 SQL 控制台、右侧非模态检视栏）；按能力标志动态裁剪操作；MCP 提供受控只读与写入工具 | 不直接构造驱动连接串；不持有远程连接对象 |

职责划分原因：方言目录 SQL、标识符引用、占位符语法（`?`、`$1`、`@p0`）、URL 模板与安全分类集中在 Go 控制面单点实现，消除五语言方言实现重复与漂移并控制 256 KiB 插件体积；驱动装载、协议握手、参数绑定执行、类型转换与 LOB 读取与运行时强相关，由插件实现；两者通过无方言耦合的动作与结果契约解耦。

### 3.2 插件标识与变体

插件 ID 为 `db.manager`，版本 `1.0.0`，Go 包 `internal/dbmanager` 提供 `PluginID`、`PluginVer` 常量。`internal/assets/variants.go` 新增 `PluginIDDBManager = "db.manager"` 与 6 个变体：

| 变体 ID | 运行时 | 适用条件 | 产物路径 | 源码路径 | 入口 |
| --- | --- | --- | --- | --- | --- |
| `java5-universal` | java | Java 5+，固定最低版本基线，字节码主版本 49 | `dist/plugins/DbManagerPlugin.class` | `plugins/db_manager/java/DbManagerPlugin.java` | 单类 `equals(Object)` 入口，经 `RandomizeClassName` 改名 |
| `php53-universal` | php | PHP 5.3–8.x，固定基线 | `dist/plugins/db_manager.php` | `plugins/db_manager/php/db_manager.php` | 返回闭包 `function ($action, $args)` |
| `net35-universal` | dotnet | .NET Framework 3.5 / Mono / C# 3.0 基线 | `dist/plugins/DbManagerPlugin.dll` | `plugins/db_manager/dotnet/DbManagerPlugin.cs` | `NoOnePlugin.Equals(object)` |
| `net8-universal` | dotnet | .NET 8+ Core 特化，`RequireCore=true` | `dist/plugins/DbManagerPlugin_net8.dll` | `plugins/db_manager/dotnet/DbManagerPluginModern.cs` | `NoOnePlugin.Equals(object)` |
| `node16-universal` | nodejs | Node.js 16+ 基线 | `dist/plugins/db_manager.js` | `plugins/db_manager/node/db_manager.js` | 导出 `{ exec, close }` 对象 |
| `asp-universal` | asp | Classic ASP JScript ES3 基线 | `dist/plugins/db_manager.asp.js` | `plugins/db_manager/asp/db_manager.asp.js` | `Function("action", "ctx", src)` 函数体，返回 `true` |

变体取舍说明：

- Java 仅提供一个 `java5-universal` 基线。JDBC 3.0 核心接口覆盖连接、语句、元数据、事务、游标与 `Statement.cancel`；Java 7+ 新增的连接超时与 `Connection.abort` 通过反射探测；具体 JDBC 驱动由目标 JVM 决定，特化插件不会改变驱动的类版本要求。
- PHP 与 ASP 的数据库扩展 API 在基线语法内保持一致，数据库能力差异由运行时探测与后端选择处理，无需 OS 特化。
- .NET 提供 `net8-universal`，在 Core 运行时使用 `AssemblyLoadContext`/依赖解析与更新的加密默认配置，并可在缺失时加载目标机依赖程序集；`net35-universal` 保持单文件反射实现。
- Node.js 20 与更高版本继续选择 `node16-universal`，SQLite 不依赖 `node:sqlite`。

插件加入后业务变体总数由 67 增至 73，总变体由 69 增至 75，Java 插件产物由 20 个增至 21 个；同步更新 [connectors-plugins.md](../subsystems/connectors-plugins.md)、`arch_test.go` 中的产物数量与字节码检查、`scripts/build-assets.sh` 与 `internal/assets/dist/sources.sha256`。

## 4. 统一插件协议

### 4.1 动作与公共参数

插件沿用现有 ABI：`exec`/`close` 入口；成功返回 map 中 `ok="1"`，失败返回 `ok="0"`、`error_code`、`error_message`，附加 `sql_state`、`vendor_code` 时保留原始值。`args` 采用短键，连接规格与业务参数分离。

| 键 | 类型 | 含义 |
| --- | --- | --- |
| `a` | string | 动作：`hello`、`open`、`test`、`close`、`ping`、`query`、`exec`、`meta_fallback`、`tx`、`fetch`、`close_cursor`、`cancel`、`drivers` |
| `sid` | string | 有状态运行时的会话 ID；无状态运行时为空或不传 |
| `c` | map | 连接规格，字段见 4.2 |
| `q` | string | 单条 SQL 文本（UTF-8，含控制面生成的方言目录查询与参数化行变更语句） |
| `p` | list&lt;map&gt; | 可选类型化绑定参数列表，元素为 `{"k": kind, "v": value}`（`k` 取 `null`/`int`/`float`/`decimal`/`bool`/`text`/`binary`/`date`/`time`/`timestamp`），供 `query` 与 `exec` 使用预编译参数绑定 |
| `st` | list&lt;string&gt; | 批量语句列表，用于 `exec` 原子事务或脚本批量执行 |
| `atomic` | bool | `exec` 携带 `st` 时是否在单连接事务内执行全部语句 |
| `min_aff` / `max_aff` | int | 可选受影响行数下界/上界断言（例如单行更新设置 `max_aff=1`、单行删除设置 `min_aff=1, max_aff=1`）；不满足时插件在当前语句事务内自动回滚并返回 `constraint_violation` |
| `mx` | int | 本次返回最大行数，默认 200，上限 1000；`0` 表示仅执行不取行 |
| `bb` | int | 结果 JSON 字节预算，默认 524288，控制面硬上限 524288；非 Body `TrafficProfile` 未升级流时由控制面自动下调至载体明文上限 |
| `pb` | int | 单个文本/二进制单元格预览字节数，默认 16384，上限 65536 |
| `qid` | string | 游标 ID，用于 `fetch` 与 `close_cursor` |
| `op` | string | `tx` 使用 `begin`/`commit`/`rollback`；`meta_fallback` 使用 `databases`/`schemas`/`tables`/`columns`/`indexes`/`foreign_keys` |
| `cat` | map | `meta_fallback` 原生驱动元数据过滤参数：`catalog`、`schema`、`table`、`types` |
| `libs` | list&lt;string&gt; | `drivers` 动作检查的目标机 JAR/程序集/CLI 路径列表 |
| `to` | int | 查询超时毫秒，上限 30000 |
| `ro` | bool | 是否请求只读会话，后端支持时在连接/事务级开启只读模式 |

输出外层的传输字段固定为：

| 键 | 含义 |
| --- | --- |
| `ok` | `"1"` 成功，`"0"` 失败 |
| `mode` | `"stateful"` 或 `"stateless"` |
| `sid` | 插件分配的会话 ID；无状态时为空字符串 |
| `rj` | 结果 JSON 的 UTF-8 字节（NTLV bytes 或 string）；`z="g"` 时为 Gzip 压缩后的字节 |
| `z` | 可选，值为 `"g"` 表示 `rj` 已经 Gzip |
| `sz` | 压缩前结果 JSON 字节数 |
| `error_code` / `error_message` / `sql_state` / `vendor_code` | 失败信息，成功时不出现 |

结果 JSON 文本上限 512 KiB，按最终编码后的 UTF-8 字节计算，包含 JSON 转义与二进制 Base64 膨胀。插件在写入每一行、每个单元格前检查剩余预算；预算耗尽时截断当前单元格预览或停止追加行，设置 `truncated`、`budget_exhausted` 与 `has_more`。控制面收到 `rj` 后校验 `sz` 不超过 4 MiB、解压后长度等于 `sz`、字节数不超过硬上限，再解析 JSON。512 KiB 结果留在 1 MiB 帧上限内，为 NTLV map 键、连接器响应封装与错误信息保留空间。

### 4.2 连接规格 `c`

连接规格由控制面 `BuildConnectionSpec` 生成，插件按当前运行时读取相关字段：

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `engine` | string | `mysql`、`mariadb`、`postgresql`、`oracle`、`dm`、`opengauss`、`gaussdb`、`gaussdb_mysql`、`sqlite`、`kingbase`、`sqlserver`、`generic` |
| `family` | string | 控制面归一化的方言族：`mysql`、`postgresql`、`oracle`、`sqlite`、`sqlserver` |
| `backend` | string | 运行时特定后端选择：Java 为驱动类；PHP 为 `mysqli`/`pdo_mysql`/`pgsql`/`oci8`/`pdo_oci`/`sqlsrv`/`sqlite3`/`odbc`/`pdo_odbc`；.NET 为 Provider 类型；Node 为 `mysql_wire`/`pg_wire`/`sqlite_cli`/`cli`；ASP 为 Provider 名称 |
| `url` / `dsn` / `connstr` | string | 由 Go 生成的 JDBC URL、PHP DSN 或 ADO/ODBC 连接串；密码字段可被外层 `pass` 覆盖 |
| `driver` | string | 显式驱动类、Provider 类型或驱动名称 |
| `libs` | list&lt;string&gt; | 目标机驱动 JAR、依赖 JAR、Provider 程序集或 CLI 路径 |
| `host` / `port` | string / int | 目标主机视角的地址与端口 |
| `database` / `schema` | string | 数据库名与默认模式；SQLite 的 `database` 为目标文件路径 |
| `user` / `pass` | string | 明文用户名与密码 |
| `props` | map&lt;string,string&gt; | 透传连接属性：SSL、字符集、超时、驱动专属参数 |
| `after` | list&lt;string&gt; | 连接建立后执行的会话初始化 SQL，例如 `SET statement_timeout`、`ALTER SESSION SET CURRENT_SCHEMA`、`PRAGMA busy_timeout` |
| `connect_timeout_ms` / `query_timeout_ms` | int | 连接与查询超时 |
| `read_only` | bool | 会话只读请求 |
| `preview_bytes` | int | 单元格预览上限 |

### 4.3 结果 JSON 结构

```json
{
  "kind": "rows",
  "server": {
    "product": "PostgreSQL",
    "version": "16.4",
    "driver": "org.postgresql.Driver",
    "driver_version": "42.7.4",
    "backend": "pgsql"
  },
  "session": {
    "mode": "stateful",
    "transaction": "none",
    "read_only": false
  },
  "columns": [
    {
      "name": "id",
      "label": "id",
      "kind": "int",
      "native_type": "bigint",
      "precision": 20,
      "scale": 0,
      "nullable": false,
      "schema": "public",
      "table": "users"
    },
    {
      "name": "note",
      "label": "note",
      "kind": "text",
      "native_type": "text",
      "nullable": true
    },
    {
      "name": "avatar",
      "label": "avatar",
      "kind": "binary",
      "native_type": "bytea",
      "nullable": true
    }
  ],
  "rows": [
    ["9007199254740993", "NULL", null],
    ["9007199254740994", null, {"$bin": "iVBORw0KGgo=", "size": 8, "truncated": false}]
  ],
  "row_count": 2,
  "has_more": true,
  "cursor_id": "c1",
  "truncated": false,
  "budget_exhausted": false,
  "elapsed_ms": 14,
  "capabilities": {
    "transactions_interactive": true,
    "transactions_batch": true,
    "cursors": true,
    "cancel": true,
    "ddl_extract": true,
    "binary_cells": true,
    "read_only_session": true
  }
}
```

单元格编码规则：

| 单元格类型 | JSON 表示 | 说明 |
| --- | --- | --- |
| SQL NULL | `null` | 与文本 `"NULL"`、空字符串、`"null"` 严格区分 |
| 文本、整数、小数、布尔、日期时间、UUID、JSON、几何等标量 | JSON 字符串 | 保存驱动输出的规范十进制或日期文本；列 `kind` 给出语义；避免 JavaScript 数字精度损失与日期时区自动转换 |
| 二进制 | 对象 `{"$bin": base64, "size": 完整字节数或已读字节数, "truncated": bool}` | `bytea`、`BLOB`、`VARBINARY`、`IMAGE`、SQLite BLOB、Oracle RAW/BLOB 等；超过 `pb` 时仅返回前缀并标记截断 |
| 数组、枚举、区间等复合类型 | JSON 字符串 | 使用驱动字符串表示、JSON 文本或 `[a,b]` 形式，列 `kind` 记录 `native_type`，前端按文本展示 |

列 `kind` 取值为 `int`、`float`、`decimal`、`bool`、`text`、`json`、`date`、`time`、`timestamp`、`timestamp_tz`、`binary`、`uuid`、`geometry`、`array`、`unknown`，由插件根据驱动字段类型与引擎映射生成；`native_type` 保留驱动原始类型名，`precision`/`scale` 保留数值元数据，`nullable` 来自结果集元数据。前端展示与导出使用 `kind` 决定格式化方式，结果本身不丢失精度。

### 4.4 会话、游标与事务模型

| 能力 | 有状态运行时（Java、.NET、Node Wire） | 无状态运行时（PHP、Classic ASP、Node CLI） |
| --- | --- | --- |
| 会话与实例亲和 | `open` 建立连接并分配 `sid`；控制面将 `sid` 与响应的 `(EndpointID, BootInstanceID)` 强绑定；插件静态会话表保存连接、最后使用时间、事务状态、活动语句与游标，默认空闲 600 秒过期，上限 16 个会话 | `open` 建立连接验证后关闭，返回 `mode=stateless`、`sid=""`、服务端信息与能力；后续每次调用携带 `c` 重新连接并关闭 |
| 交互事务 | `tx begin/commit/rollback` 在同一连接上生效；会话断开时未提交事务由数据库回滚；插件 `close` 回滚残留事务 | 不提供交互事务；`exec` 携带 `st` 与 `atomic=true` 在单次调用、单连接、单事务内顺序执行全部语句，任一失败回滚并返回逐语句结果 |
| 游标 | Java、`net35`/`net8` 与 Node PostgreSQL Wire（Extended Query `Portal`）在结果超过 `mx` 或字节预算时保留游标上下文并返回 `qid`；`fetch` 继续取页，`close_cursor` 释放，空闲 180 秒关闭，每会话最多 4 个游标；Node MySQL Wire 不跨请求挂起未读完的 `COM_QUERY` 流，`capabilities.cursors=false` | 不保留游标；`has_more=true` 表示结果被行数或预算截断；下一页需重新执行分页 SQL，或改由导出任务按方言分页包装读取 |
| 取消与传输通道 | HTTP/HTTPS 站点调用 `query`/`exec`/`fetch`/`cancel` 统一设置 `PluginExecRequest{ForceUnary: true}`，绕过持久流 `MuxSession` 的同步 `StreamID = 0` 队列，由容器并发请求线程执行 `Statement.cancel()`/`DbCommand.Cancel()`/PG `CancelRequest`/MySQL 独立 `KILL QUERY`；原生 `ws://`/`wss://`（`java_raw_ws`）无独立 HTTP 通道，`capabilities.cancel=false` | 当前请求无法被第二个插件调用中断；依赖驱动连接超时、查询超时与服务端 `statement_timeout` 类设置；控制面超时后记录 `exec_timeout`，远程请求可能继续到 Web 运行时超时 |
| 只读会话 | 连接/事务层强制执行 `setReadOnly(true)`、只读事务或只读打开模式（如 SQLite `open_mode=1`）；插件返回 `read_only_session` 能力标志 | 连接后执行引擎支持的只读会话设置或只读文件打开标志；MySQL 只读只约束 DML，不阻止 `SELECT ... INTO OUTFILE`，由 SQL 分类器先行拒绝 |
| 状态失效与多 Worker 保护 | 若返回 `session_not_found` 且响应 `EndpointID` 或 `BootInstanceID` 与会话创建记录不一致，说明站点处于多 Worker 非粘滞负载均衡环境，控制面立即返回 `worker_affinity_lost` 并禁止静默重连；同一 Worker 上仅对无活动事务、无游标且尚未发送写语句的过期会话允许重连；写语句发出后的超时与连接中断不自动重试 | 无跨请求会话；每次调用独立连接，失败直接返回 |

节点运行时（Node.js）使用连接器 `pluginExecAsync` 异步路径时，Wire 会话与 PG `Portal` 游标可跨 HTTP 请求保存在 `vm` 上下文闭包中；缓存淘汰或 `plugin_unload` 触发 `close` 时同步销毁全部 socket 与定时器。

### 4.5 错误模型

控制面保留插件返回的 `error_code`、`error_message`、`sql_state`、`vendor_code`，通过 `internal/dbmanager/errors.go` 将常见 SQLSTATE 与厂商码映射为稳定的对外错误码；原始错误信息完整返回并写入查询历史与活动审计，不截断为 300 字符。Godzilla 使用 `errMsg` 传递更新成功文本的做法被移除。

| 对外错误码 | 触发来源 | 前端与调用方处理 |
| --- | --- | --- |
| `invalid_argument` | 参数校验失败、缺少 SQL、键为空的行变更 | 高亮表单字段，不发送远端调用 |
| `connection_not_found` | 连接配置 ID 不存在 | 刷新连接列表 |
| `engine_unsupported` | 当前运行时后端矩阵不支持该引擎 | 展示能力矩阵与后端安装要求 |
| `driver_missing` | 未配置驱动且目标类路径/扩展/Provider/CLI 均不可用 | 打开驱动诊断面板，展示候选与安装路径 |
| `driver_load_failed` | `ClassNotFoundException`、依赖缺失、程序集解析失败、`dl()` 关闭 | 展示缺失类名/程序集与搜索路径 |
| `driver_jvm_incompatible` | 驱动类主版本高于目标 JVM `java.class.version`，或 DM 等驱动报告 JDK 不匹配 | 展示驱动要求字节码版本与目标运行时版本，推荐匹配的 JAR 变体 |
| `driver_native_load_failed` / `driver_native_already_loaded` | SQLite 原生库解压/加载失败，或已被同一 JVM 另一 `ClassLoader` 加载 | 检查 `java.io.tmpdir`、`org.sqlite.tmpdir`、可执行权限，或提示复用容器级驱动 JAR |
| `provider_missing` / `cli_missing` | ODBC/OLE DB Provider 未注册、ADO.NET Provider 程序集不存在、目标 CLI 不存在 | 展示 Provider/CLI 名称与当前可用后端列表 |
| `connect_failed` | 网络不可达、端口拒绝、服务端握手失败、SQLite 文件路径错误 | 保留目标主机视角的地址与底层错误 |
| `auth_failed` | 凭据错误、认证插件不支持（如标准 PG 驱动连接纯 `sha256`/SM3 认证的 openGauss/GaussDB）、SYSDBA 禁止远程登录 | 保留认证方式与错误详情，提示匹配的厂商驱动 |
| `tls_failed` | 证书校验、SSL 模式冲突、客户端证书缺失、旧版驻留 Node 连接器未放行 `tls` 模块 | 展示 SSL 参数、驱动提示或重新引导连接器建议 |
| `timeout` / `cancelled` | 连接超时、语句超时、取消成功 | 标记查询状态；取消后丢弃游标 |
| `connection_lost` | 连接中断、数据库重启、服务器关闭会话 | 关闭当前会话与游标；写操作标记状态未知 |
| `worker_affinity_lost` | 有状态会话请求落到不同 `EndpointID`/`BootInstanceID` 的目标 Worker | 终止本地会话状态，提示多 Worker 非粘滞环境并引导改用单次原子批量模式或持久流 |
| `payload_exceeds_carrier_limit` | 未升级流且非 Body `TrafficProfile`（4 KiB 上限）不足以承载请求 SQL/连接规格或导出任务 | 提示切换 Body 流量模板、缩短单次 SQL 或先升级持久流传输 |
| `sql_syntax_error` | 语法错误 | 保留 SQLSTATE 与位置信息 |
| `permission_denied` | 权限不足、对象不可见 | 提示所需权限，不自动重试 |
| `object_not_found` | 表、模式、数据库或游标不存在 | 刷新当前库/模式对象列表 |
| `constraint_violation` | 主键、外键、非空、检查约束、唯一约束失败，或行变更受影响行数超出 `min_aff`/`max_aff` 断言已回滚 | 网格暂存变更队列高亮失败行与单元格，保留全部未提交草稿 |
| `transaction_conflict` | 死锁、序列化失败、锁等待超时 | 提示回滚后重试 |
| `transaction_state_error` | 事务失败后的提交、无事务回滚、只读会话写操作、同一有状态会话并发语句冲突 | 重置事务状态栏 |
| `read_only_violation` | MCP 只读工具收到写分类/危险函数语句，或目标后端不支持只读会话保护且查询超出安全子集 | 返回分类原因；引导使用 `db_execute` 或管理界面 |
| `result_too_large` / `cell_truncated` | 结果超出帧或预算、单元格预览截断 | 降低页大小、使用游标翻页或导出；`cell_truncated` 仅作为单元格级截断标记，外层调用仍按成功返回 |
| `cursor_not_found` / `cursor_expired` / `session_not_found` / `session_expired` | 同一 Worker 内游标或会话过期失效 | 重新执行查询或提示事务已断开 |
| `capability_unsupported` | 无状态运行时请求交互事务/游标/取消，原生 `ws://` 站点请求并发取消，或后端不支持原生元数据回退 | 按能力标志隐藏或禁用入口 |
| `export_failed` / `export_cancelled` | 导出任务失败或用户取消 | 保留部分产物路径与错误详情 |
| `path_outside_allowed_roots` | MCP 调用中 SQLite 文件路径或驱动路径超出站点 `allowed_roots` | 返回越界路径；调整 MCP 白名单或使用桌面会话 |
| `exec_failed` | 插件内部未分类异常、JSON 编码失败、预算编码错误 | 记录日志并返回错误码 |

SQLSTATE 映射覆盖 `08xxx` 连接异常、`28xxx` 认证异常、`42xxx` 语法与对象权限（`42501`、`42P01`、`42703`）、`23xxx` 约束冲突、`40xxx` 事务失败（`40001`、`40P01`、MySQL 1213）、`57014` 查询取消、`55P03` 锁不可用、`22001` 字符串超长；Oracle `ORA-00942`、`ORA-01017`、`ORA-01013`、`ORA-12899`，MySQL `1045`、`1146`、`1064`、`1317`，SQLite 常用结果码与错误文本一并映射；未知错误保留 `exec_failed` 与原始 SQLSTATE/厂商码。

## 5. Java 数据库兼容设计

### 5.1 驱动加载架构

Java 插件保持单个顶层类 `DbManagerPlugin`，覆写 `public boolean equals(Object obj)` 协议入口（接收 `Object[]{"exec", args, out}` 与 `Object[]{"close"}`；对 `"exec"` 与 `"close"` 动作在所有成功与业务错误分支均返回 `true`，避免触发 `NoOneConnector.java` 的 `Hashtable` 旧版参数回退），静态成员维护会话表、游标表、驱动缓存与类加载器缓存。所有类加载与执行使用 Java 5 可编译 API，Java 7+ 能力由反射调用。

驱动解析顺序：

1. 连接配置 `driver` 显式指定的驱动类，配合 `libs` 中的 JAR 文件或目录；若当前容器类加载器（TCCL / 系统类加载器）已可直接加载目标驱动且 `libs` 未显式指定覆盖，优先复用容器已有驱动类。
2. `libs` 目录/JAR 中的 `META-INF/services/java.sql.Driver` 服务声明；解析出全部驱动类并尝试 `Driver.connect(url, props)`，驱动返回 `null` 时尝试下一个候选。此方式覆盖华为 GaussDB、达梦、金仓等类名随发行版变化的驱动。
3. 引擎候选驱动类列表（见 5.2），依次尝试目标 `URLClassLoader`、线程上下文类加载器（TCCL）、插件自身类加载器与系统类加载器已可见的类。
4. 目标容器 `DriverManager` 已注册驱动作为最终回退；插件自身优先直接调用 `Driver.connect`，减少对 `DriverManager` 类加载器可见性的依赖与全局注册副作用。

类加载与版本检查：

- `libs` 非空时按“规范化 JAR 文件绝对路径集合 + 各文件 `length/lastModified` 指纹”缓存并复用以 TCCL 为父加载器的 `URLClassLoader`；依赖 BouncyCastle 等库的多 JAR 场景随同目录一并加入，且连接测试、会话重连不重复创建加载器实例，避免 `xerial/sqlite-jdbc` 等含 JNI 原生库的驱动在同一 JVM 内因跨 `ClassLoader` 重复加载本地库触发 `UnsatisfiedLinkError`。
- 加载驱动前读取 JAR 根目录（显式跳过 `META-INF/versions/` 多版本目录以兼容 Multi-Release JAR）下目标驱动类文件头部的 `major_version`（字节偏移 6–7，按大端读取），与目标 JVM 标准系统属性 `java.class.version`（Java 5 起提供，如 `"49.0"`、`"52.0"`）比较；高于目标 JVM 主版本时直接返回 `driver_jvm_incompatible`，附带驱动所需主版本、目标 JVM 类版本与 JAR 路径。
- 捕获 `ClassNotFoundException`、`NoClassDefFoundError`、`UnsupportedClassVersionError`、`ServiceConfigurationError`、`UnsatisfiedLinkError`、`LinkageError`：其中 `UnsatisfiedLinkError` 消息包含 `already loaded in another classloader` 时映射 `driver_native_already_loaded`，其余原生库错误映射 `driver_native_load_failed`，类版本错误映射 `driver_jvm_incompatible`，类缺失映射 `driver_load_failed`，错误消息保留类名与候选路径。
- `Properties` 传入 `user`、`password` 与引擎属性；URL 不包含密码。插件 `close` 动作关闭全部连接、语句、结果集，仅对由插件自身 `URLClassLoader` 加载的已知驱动后台清理线程（如校验 `cls.getClassLoader() == pluginUrlClassLoader` 后的 `AbandonedConnectionCleanupThread`）反射触发停止，随后反射调用 `URLClassLoader.close()`（Java 7+）并清空缓存，确保不影响宿主 Web 应用自身的 JDBC 驱动线程。
- 驱动 JAR 通过目标机文件路径引用。Java 站点具备 `fs.manager`，前端连接对话框提供“上传驱动 JAR 到目标机目录”入口：调用现有文件上传传输任务写入目标目录，再把目录或文件路径填入 `driverLibs`；上传完成后调用 `drivers` 动作检查 JAR 清单、驱动服务声明、驱动类主版本与 Manifest 版本。
- 驱动 JAR 仍由用户部署在目标机；NoOne 不随包分发 Oracle、达梦、金仓、华为 GaussDB 等厂商驱动，MySQL、PostgreSQL、SQLite 驱动也由目标环境提供，以适配不同 JDK 与数据库版本并规避许可差异。

`drivers` 动作返回结构（放入结果 JSON `kind=drivers`）：

```json
{
  "kind": "drivers",
  "runtime": {"language": "java", "version": "1.8.0_392", "class_major": 52},
  "jars": [
    {
      "path": "/opt/noone/drivers/postgresql-42.7.4.jar",
      "size": 1087517,
      "manifest_version": "42.7.4",
      "services": ["org.postgresql.Driver"],
      "class_majors": {"org.postgresql.Driver": 52},
      "compatible": true,
      "errors": []
    }
  ],
  "candidates": [
    {"driver": "org.postgresql.Driver", "loaded": true, "source": "libs", "compatible": true}
  ]
}
```

### 5.2 引擎适配矩阵

| 引擎 | 默认端口 | 驱动类候选 | JDBC URL 模板 | 关键属性与会话初始化 | 编目、DDL 与分页 |
| --- | --- | --- | --- | --- | --- |
| MySQL / MariaDB | 3306 | `com.mysql.cj.jdbc.Driver`、`com.mysql.jdbc.Driver`；MariaDB 驱动使用独立引擎 `mariadb` 与 `org.mariadb.jdbc.Driver` | `jdbc:mysql://host:port/database` | Properties：`user`、`password`、`connectTimeout`、`socketTimeout`、`characterEncoding`、`sslMode` 或旧驱动 `useSSL`/`requireSSL`/`verifyServerCertificate`、按需 `allowPublicKeyRetrieval`、`connectionTimeZone`/`serverTimezone` 由高级属性提供；连接后按需设置 `SESSION max_execution_time`（仅 SELECT 生效，旧版本忽略失败） | `information_schema` 查询数据库、表、视图、列、索引、外键、例程、触发器；表结构优先 `SHOW CREATE TABLE`；分页 `LIMIT n OFFSET m`；标识符反引号 |
| PostgreSQL | 5432 | `org.postgresql.Driver` | `jdbc:postgresql://host:port/database` | Properties：`user`、`password`、`connectTimeout`（秒）、`socketTimeout`（秒）、`loginTimeout`、`currentSchema`、`ApplicationName`、`sslmode`、`readOnly`；连接后 `SET statement_timeout = <ms>`（探测失败则仅保留驱动超时） | `information_schema` + `pg_catalog`；`pg_get_viewdef`、`pg_indexes.indexdef`；表 DDL 由列、默认值、约束、索引拼装；分页 `LIMIT n OFFSET m`；标识符双引号 |
| Oracle | 1521 | `oracle.jdbc.OracleDriver`、`oracle.jdbc.driver.OracleDriver` | Service Name：`jdbc:oracle:thin:@//host:port/service`；SID：`jdbc:oracle:thin:@host:port:SID` | Properties：`user`、`password`、`internal_logon=sysdba|sysoper`（仅 `sys` 用户，界面提供独立下拉框）、`oracle.net.CONNECT_TIMEOUT`、`oracle.jdbc.ReadTimeout`、`defaultRowPrefetch`、`remarksReporting`、`oracle.net.ssl_server_dn_match` 等按驱动透传；切换模式执行 `ALTER SESSION SET CURRENT_SCHEMA = "schema"` | `ALL_USERS`/`ALL_TABLES`/`ALL_VIEWS`/`ALL_TAB_COLUMNS`/`ALL_CONSTRAINTS`/`ALL_CONS_COLUMNS`/`ALL_INDEXES`/`ALL_IND_COLUMNS`/`ALL_TRIGGERS`/`ALL_SEQUENCES`，按 `OWNER` 过滤；DDL 优先 `DBMS_METADATA.GET_DDL`，无权限时按元数据拼装；分页优先探测 `OFFSET ... ROWS FETCH NEXT`，失败回退 `ROWNUM` 子查询包装 |
| 达梦 DM | 5236 | `dm.jdbc.driver.DmDriver` | `jdbc:dm://host:port?prop=value` 或 `jdbc:dm://?host=...&port=...`（禁止在端口后拼接 `/database` 路径段） | 驱动属性名区分大小写；连接配置中的 `database`/`schema` 统一映射至 `schema` 属性或连接后 `SET SCHEMA "schema"`；透传 `compatibleMode`、`resultSetType`、连接/读写超时；驱动 JAR 匹配 JDK，检测失败返回 `driver_jvm_incompatible` | 优先探测 Oracle 兼容数据字典视图；DDL 依次尝试 `DBMS_METADATA.GET_DDL`、`SP_TABLEDEF(schema, table)` 与元数据拼装；分页探测 `LIMIT/OFFSET`，失败回退 `ROWNUM` 子查询；`compatibleMode=oracle` 时按 Oracle 类型与引号规则处理 |
| openGauss | 5432（部署决定） | `org.opengauss.Driver`（2.0.1+）；旧驱动 `org.postgresql.Driver` | 新驱动 `jdbc:opengauss://host:port/database`；旧驱动 `jdbc:postgresql://host:port/database` | 属性与 PostgreSQL 兼容；服务端启用私有 `sha256`/SM3 认证而客户端使用标准 PG 驱动时精准映射 `auth_failed` 并提示改用 openGauss 驱动；连接后按支持情况设置 `statement_timeout`、`currentSchema`/`search_path` | 优先 PG 系统表与 `information_schema`；按版本探测缺失视图；分页 `LIMIT n OFFSET m`；标识符双引号 |
| 华为 GaussDB | 部署决定，通常 8000 或自定义 | 候选 `com.huawei.gaussdb.jdbc.Driver`、`com.huawei.gauss200.jdbc.Driver`；最终以驱动 JAR 服务声明为准 | URL 前缀与驱动匹配，候选 `jdbc:gaussdb://host:port/database`；旧版 DWS 驱动可能使用 `jdbc:postgresql://` 前缀，控制面按解析出的驱动类选择并允许覆盖 | 属性按版本透传；连接后探测 `version()` 与 `SHOW server_version`，归一化分布式/集中式能力；私有认证协议不匹配映射 `auth_failed`；`statement_timeout`、SSL 参数按探测结果设置 | 以 PG/M compatibility 目录为主，逐项探测 `information_schema`、`pg_catalog` 与华为兼容视图；DDL 拼装；分页按探测选择 `LIMIT/OFFSET` 或 `ROWNUM`；不依赖固定目录 SQL |
| GaussDB(for MySQL) | 3306（实例端口） | 同 MySQL Connector/J；MySQL 8 特性需要 8.x 驱动 | `jdbc:mysql://host:port/database` | 同 MySQL；服务端版本由 `DatabaseMetaData` 与 `SELECT VERSION()` 确认 | 同 MySQL 方言族 |
| SQLite | 无 | `org.sqlite.JDBC` | `jdbc:sqlite:/target/path.db`；允许 `:memory:` 与 `urlOverride` | URL 参数或 Properties 设置 `busy_timeout`、`journal_mode`；只读会话强制附加 `open_mode=1`（`SQLITE_OPEN_READONLY`）；连接后执行 `PRAGMA busy_timeout=<ms>`；扩展加载保持关闭；驱动原生库解压到 `java.io.tmpdir` 或 `org.sqlite.tmpdir` | `PRAGMA database_list`、`sqlite_master`、`PRAGMA table_xinfo`、`PRAGMA index_list`、`PRAGMA index_info`、`PRAGMA foreign_key_list`；DDL 直接取 `sqlite_master.sql`；分页 `LIMIT n OFFSET m`；动态类型按单元格值类型映射 |
| KingbaseES V8 | 54321 | `com.kingbase8.Driver`；旧版候选 `com.kingbase.Driver` | V8：`jdbc:kingbase8://host:port/database`；旧版候选 `jdbc:kingbase://host:port/database` | Properties：`user`、`password`、`currentSchema`、`connectTimeout`（秒，默认 10）、`socketTimeout`（秒）、`loginTimeout`、`cancelSignalTimeout`、`clientEncoding`、`ApplicationName`、`initParams`、`options`、`sslmode`；同目录加载 `bcprov-jdk18on` 支撑 sm3/sm4；连接后先探测 `SHOW database_mode`（`oracle`/`pg`/`mysql`）再设置 `statement_timeout` | 按 `database_mode` 选择 `pg_catalog`/`information_schema` 或 Oracle 兼容数据字典视图；DDL 拼装或 `pg_get_viewdef`；分页 `LIMIT n OFFSET m`，失败回退 `ROWNUM` |
| SQL Server（扩展） | 1433 | `com.microsoft.sqlserver.jdbc.SQLServerDriver` | `jdbc:sqlserver://host:port;databaseName=db;encrypt=true|false;trustServerCertificate=true|false` | Properties 或 URL 属性；`loginTimeout`、`socketTimeout`、`queryTimeout`、`applicationName` | `sys.databases`、`sys.schemas`、`sys.tables`、`sys.views`、`sys.columns`、`sys.indexes`、`sys.foreign_keys`；分页 `ORDER BY ... OFFSET ... FETCH NEXT ...`；标识符方括号 |

### 5.3 JDK 与驱动版本兼容

| 驱动 | JDK 要求与选择 | 处理方式 |
| --- | --- | --- |
| MySQL Connector/J | 8.x 驱动要求 Java 8+；5.1.x 可运行于更老的 JVM；MySQL 8 默认 `caching_sha2_password` 需要支持该插件的驱动或 TLS/RSA 公钥获取 | 驱动检测报告驱动版本与类主版本；JDK 5/6/7 目标机提示使用匹配旧版驱动；认证失败保留服务端认证插件信息；不自动开启 `allowPublicKeyRetrieval` |
| PostgreSQL JDBC | 新版驱动要求 Java 8+，旧版本逐代降低 | 以类主版本预检为准；不假定驱动版本 |
| Oracle JDBC | 驱动包按 JDK 分为 ojdbc5/6/7/8/11/17 等 | 目标机按 JDK 放置对应 JAR；检测结果展示类主版本与服务端版本 |
| 达梦 DM | 官方按 JDK 提供 `DmJdbcDriver6/7/8/11.jar` 与旧命名 `16/17/18` | 类主版本不匹配时直接提示安装匹配 JAR；兼容 DM 的报错文本映射到 `driver_jvm_incompatible` |
| openGauss | 仓库推荐 JDK 1.8 编译；新包名驱动与旧 `postgresql.jar` 并存 | 读取服务声明；新旧包与 URL 前缀配对尝试；失败时返回实际尝试的驱动类与 URL 前缀 |
| 华为 GaussDB | 不同发行版驱动 JAR 的 JDK 要求不同 | 服务声明解析、类版本预检与显式覆盖字段联合处理 |
| SQLite JDBC | 版本对应不同最低 JDK；需要平台原生库 | 类版本预检；原生库加载错误映射 `driver_native_load_failed`；目标机可配置临时目录 |
| KingbaseES | `kingbase8-8.6.0.jre6.jar`、`.jre7.jar`、`kingbase8-8.6.0.jar` 分别面向 JDK 6、7、8 | 同目录依赖加载；主 JAR 版本不匹配时提示对应 JAR 文件名 |

### 5.4 SQL 方言与元数据能力探测

控制面不直接把某一种数据库的系统表假设应用到所有“PostgreSQL 兼容”或“Oracle 兼容”产品，采用统一探测流程：

1. `open`/`test`：插件建立连接，返回原生服务端信息，例如 JDBC `DatabaseMetaData.getDatabaseProductName()`、`getProductVersion()`、`getDriverName()`、`getDriverVersion()`、`getIdentifierQuoteString()`、`supportsTransactions()`。
2. 控制面按 `server.product` 与 `server.version` 归一化引擎 `flavor`，例如区分 `openGauss` 与 `GaussDB`、Oracle 11g 与 12c+、MySQL 5.7 与 8.x、Kingbase 兼容模式。
3. 控制面按优先级通过插件 `query` 动作执行只读探测查询，只取 `WHERE 1=0` 或 `LIMIT 1` 结果以验证系统视图与列存在，例如 Kingbase `SHOW database_mode`、Oracle 12c 分页语法、`information_schema` 视图、`pg_catalog` 视图、DM 的 `SP_TABLEDEF`、`DBMS_METADATA.GET_DDL` 执行权限、SQLite `table_xinfo`。
4. 探测结果按 `site_id + connection_id + config_hash + runtime + variant_id + plugin_ver + endpoint/boot_instance_id` 缓存于控制面内存；配置或会话目标变化后失效。连接 `open` 不重复执行完整探测，仅在缓存缺失时进行。
5. SQL 目录探测全部失败时，控制面对 Java 与 .NET 调用插件 `meta_fallback` 动作回退至驱动原生元数据接口（JDBC `DatabaseMetaData.getTables/getColumns/getIndexInfo/getImportedKeys`，ADO.NET `DbConnection.GetSchema` 与 `OleDbConnection.GetOleDbSchemaTable`）；其他运行时返回明确的 `capability_unsupported` 并列出尝试过的目录查询。

主目录模板按方言族组织（全部目录 SQL 在 Go 控制面 `internal/dbmanager/catalog.go` 集中生成，下发至插件 `query` 动作执行）：

| 方言族 | 数据库/模式 | 表与视图 | 列 | 索引、约束、触发器 | DDL 来源 |
| --- | --- | --- | --- | --- | --- |
| MySQL 族 | `information_schema.SCHEMATA` | `information_schema.TABLES` 按 `TABLE_TYPE` 区分 BASE TABLE、VIEW、SYSTEM VIEW | `information_schema.COLUMNS`（`COLUMN_TYPE`、`IS_NULLABLE`、`COLUMN_DEFAULT`、`COLUMN_KEY`、`EXTRA`、`COLUMN_COMMENT`） | `STATISTICS`、`KEY_COLUMN_USAGE`、`REFERENTIAL_CONSTRAINTS`、`TRIGGERS`、`ROUTINES` | 表 `SHOW CREATE TABLE`；视图 `SHOW CREATE VIEW`；无权限时按元数据拼装 |
| PostgreSQL 族 | `information_schema.schemata` | `information_schema.tables` 与 `pg_class` 过滤系统模式 | `information_schema.columns` 与 `pg_attribute` 获取注释 | `pg_indexes`、`pg_constraint`、`pg_trigger`、`pg_description` | 视图 `pg_get_viewdef`；索引 `pg_indexes.indexdef`；表 DDL 按列、默认值、主键、唯一、外键、检查约束与索引拼装 |
| Oracle 族 | `ALL_USERS`（可选关联 `ALL_OBJECTS` 过滤非空 Schema） | `ALL_TABLES`、`ALL_VIEWS`、`ALL_OBJECTS` | `ALL_TAB_COLUMNS`、`ALL_TAB_COMMENTS`、`ALL_COL_COMMENTS` | `ALL_CONSTRAINTS`、`ALL_CONS_COLUMNS`、`ALL_INDEXES`、`ALL_IND_COLUMNS`、`ALL_TRIGGERS`、`ALL_SEQUENCES` | `DBMS_METADATA.GET_DDL`；失败时按元数据拼装；DM 增加 `SP_TABLEDEF` |
| SQLite | `PRAGMA database_list` 返回 `main` 与附加库 | `sqlite_master` 按 `type in ('table','view')` | `PRAGMA table_xinfo('table')`，保留生成列与隐藏列标志 | `PRAGMA index_list`、`PRAGMA index_info`、`PRAGMA foreign_key_list`、`sqlite_master` 中触发器 SQL | 直接读取 `sqlite_master.sql` |
| SQL Server | `sys.databases`、`sys.schemas` | `sys.tables`、`sys.views` | `sys.columns`、`sys.types`、`sys.default_constraints` | `sys.indexes`、`sys.index_columns`、`sys.foreign_keys`、`sys.foreign_key_columns`、`sys.triggers` | 按元数据拼装，或使用 `OBJECT_DEFINITION` 获取视图、触发器、存储过程定义 |

标识符引用与字面量规则由方言实现：

| 方言 | 标识符引用 | 字面量转义 | 说明 |
| --- | --- | --- | --- |
| MySQL 族 | `` `name` ``，名称内反引号加倍 | 单引号加倍并转义反斜杠、NUL；或使用十六进制字面量处理二进制 | 表浏览与元数据查询使用；行变更走插件参数绑定，避免字面量拼接 |
| PostgreSQL/openGauss/Kingbase/GaussDB | `"name"`，内部双引号加倍 | 单引号加倍；启用 `standard_conforming_strings` 时反斜杠按普通字符处理；探测设置为 `off` 时使用 `E''` 转义 | 优先参数绑定，DDL/元数据 SQL 使用受控引用 |
| Oracle/DM | `"name"`，内部双引号加倍 | 单引号加倍；大文本使用绑定参数或分块 | 名称大小写按元数据原样引用；不自动转换大小写 |
| SQLite | `"name"` 或反引号 | 单引号加倍；二进制 `X'hex'` | 表名、列名来自 `sqlite_master` 与 `table_xinfo` |
| SQL Server | `[name]`，内部 `]` 加倍 | 单引号加倍；二进制 `0xhex` | 分页排序需要稳定排序列 |

### 5.5 Java 语句执行、类型读取与行变更

`Statement.execute(sql)` 同时处理查询与更新结果：

- 查询：设置 `setFetchSize`（有状态游标默认 256 行，按驱动支持程度生效）、`setMaxRows` 为页大小加一用于判断 `has_more`、`setQueryTimeout`（秒，零值不调用）；读取 `ResultSetMetaData` 的 `getColumnLabel`、`getColumnName`、`getColumnType`、`getColumnTypeName`、`getPrecision`、`getScale`、`isNullable`、`isAutoIncrement`、`getTableName`、`getSchemaName`。
- 类型分派：实现 `java.sql.Types` 到列 `kind` 的映射；`Types.BLOB`/`BINARY`/`VARBINARY`/`LONGVARBINARY` 使用 `getBinaryStream` 或 `getBytes` 按 `pb` 读取前缀，记录实际读取长度与 `Blob.length()`（若可获取）；`CLOB`/`NCLOB`/`LONGVARCHAR`/`LONGNVARCHAR` 使用 `getCharacterStream` 读取上限字符；`NUMERIC`/`DECIMAL` 使用 `getBigDecimal` 并 `toPlainString()`；整数类型使用 `getLong` 或 `getBigDecimal`，超出长整型范围时保留 `BigDecimal.toPlainString()`；日期时间使用 `getString` 或 `getTimestamp` 格式化，避免 `toString` 因驱动不同丢失精度；`BOOLEAN`/`BIT` 输出 `true`/`false`/`1`/`0` 规范文本；`ARRAY` 读取后转换为可读文本并限制长度；驱动扩展类型（PGobject、Oracle TIMESTAMP WITH TIME ZONE、KINGBASE/高斯 interval）走 `getString()`；`getObject` 返回 `null` 时输出 `null`。
- 结果读取循环在达到行数或字节预算时停止；预算未耗尽且存在下一行时标记 `has_more`。有状态运行时保留结果集与语句作为游标；已向前读取一行用于判断 `has_more` 的采用游标内待处理行缓冲，避免丢行。
- 更新：`Statement.execute(sql)` 返回 `false` 时读取 `getUpdateCount()`，`getMoreResults()` 处理驱动附加结果；返回 `kind=update`、`affected_rows`，结果集返回行时同样遵循预算。`Statement.getWarnings()` 收集为 `warnings`。
- 事务：会话连接默认 `autoCommit=true`；`tx begin` 设置 `autoCommit=false`；事务中执行 `query/exec`；`commit`/`rollback` 后恢复 `autoCommit=true`。失败时保留驱动状态，事务失败状态由控制面与数据库 SQLSTATE 共同判断。
- 取消：会话保存当前活动 `Statement` 引用；控制面对 HTTP/HTTPS 站点以 `ForceUnary: true` 发送 `cancel` 动作，由独立容器请求线程调用 `Statement.cancel()`；同一有状态会话同一时刻只允许一个活动语句，并发语句请求直接返回 `transaction_state_error`。取消后关闭对应游标与结果集。
- 参数绑定与结构化行变更：控制面 WebAPI `/mutate` 根据表元数据、标识符引用规则与目标后端占位符语法（JDBC 使用 `?`）生成参数化 `INSERT` / `UPDATE` / `DELETE` 语句 `q`、类型化参数列表 `p` 以及受影响行数断言（单行 `update` 设置 `max_aff=1`，单行 `delete` 设置 `min_aff=1, max_aff=1`；`keys` 必须包含主键列或唯一键列，空键在控制面直接返回 `invalid_argument`），下发至插件 `exec` 动作：
  - 插件收到非空 `p` 时创建 `PreparedStatement`，按 `p[i].k` 依次调用 `setNull`、`setLong`/`setBigDecimal`、`setBoolean`、`setString`、`setBytes`、`setDate`/`setTime`/`setTimestamp`；
  - 携带 `min_aff` 或 `max_aff` 时，若当前会话不在显式事务内，插件临时启用事务执行更新并核对 `affected_rows`：超出 `[min_aff, max_aff]` 区间时立即回滚并返回 `constraint_violation`，满足区间时提交；若当前已在显式交互事务内，通过 `Savepoint`（驱动支持时）回滚单条越界变更并返回 `constraint_violation`；
  - 其余四种运行时（PHP PDO/mysqli/pgsql/oci8/sqlsrv、.NET `DbCommand.Parameters`、Node PostgreSQL Extended Query `$1..$n`、Classic ASP `ADODB.Command.Parameters`）共用同一套 `q + p + min_aff/max_aff` 契约，避免在插件内拼装方言 SQL。

### 5.6 SQL 文本处理

控制面 `internal/dbmanager/sqltext` 实现共享词法扫描器，用于语句拆分、只读分类与脚本执行：

- 词法状态覆盖单引号字符串（含 MySQL 反斜杠转义与 SQL 标准双单引号）、双引号/反引号/方括号标识符、`--`、`#`（MySQL）、`/* */` 块注释、PostgreSQL 美元引用 `$tag$...$tag$`、嵌套块注释（PostgreSQL）；未闭合字符串或注释返回 `sql_syntax_error`，停止拆分。
- 语句分隔符默认为 `;`；识别 MySQL `DELIMITER` 行指令并切换分隔符；识别 Oracle 独立 `/` 行结束 PL/SQL 块；识别 SQL Server 独立 `GO` 行作为批分隔。拆分结果保留每条语句的起止偏移与原文，界面“执行当前语句”使用光标位置选择语句。
- 只读分类规则：去除前导注释与括号后读取主关键字；`SELECT`、`SHOW`、`DESCRIBE`、`DESC`、`TABLE`（PostgreSQL）、白名单内的无赋值只读 `PRAGMA`（仅限 `database_list`、`table_info`、`table_xinfo`、`index_list`、`index_info`、`foreign_key_list`、`collation_list`、`compile_options` 且词法中不含 `=`）、不含 `ANALYZE` 的 `EXPLAIN` 归为候选读语句；`WITH` 递归解析 CTE 定义列表，按主查询关键字分类。以下形态一律归为写或高风险语句并拒绝进入只读路径：
  - `SELECT ... FOR UPDATE`/`FOR SHARE`/`LOCK IN SHARE MODE`、`SELECT ... INTO`、`SELECT ... INTO OUTFILE`/`DUMPFILE`、含写关键字的数据修改 CTE；
  - 调用具有写状态、进程管理或服务端文件/网络访问副作用的已知数据库函数（包括 PostgreSQL/openGauss/Kingbase 的 `nextval`、`setval`、`pg_terminate_backend`、`pg_cancel_backend`、`pg_reload_conf`、`pg_rotate_logfile`、`pg_read_binary_file`、`lo_import`、`lo_export`、`lo_unlink`、`dblink`、`dblink_exec`，MySQL 的 `get_lock`、`release_lock`、`sleep`，SQLite 的 `load_extension`、`fts3_tokenizer`）；
  - 任何带 `=` 赋值或不在只读白名单内的 `PRAGMA`（如 `writable_schema`、`journal_mode`、`wal_checkpoint`），以及 `CALL`、`EXEC`、`EXECUTE`、`DO`、`SET`、`ALTER`、`USE`、`BEGIN`、`COMMIT`、`ROLLBACK`、DDL、DML 与未知语句。
- MCP `db_query`（`db:read`）强制实施“静态词法分类 + 数据库连接/事务级只读”双层保护：SQLite 强制以只读标志（`open_mode=1` / `SQLITE_OPEN_READONLY`）打开；JDBC/ADO.NET/PDO/Wire 后端强制开启 `setReadOnly(true)` 与会话级 `SET TRANSACTION READ ONLY`；若目标后端不支持连接或事务级只读保护（`capabilities.read_only_session == false`），`db_query` 仅放行不含函数调用的纯表/视图投影查询，其余语句返回 `read_only_violation` 并引导使用 `db_execute`。

## 6. 其他四种运行时实现

### 6.1 PHP

实现形式：`plugins/db_manager/php/db_manager.php` 返回闭包 `function ($action, $args)`，严格 PHP 5.3 语法（`array()`、无短数组、无 `??`、无标量类型声明、无 `finally` 依赖）。所有请求级连接在调用结束时关闭，插件 `close` 清空本地静态状态。

| 引擎 | 后端优先级 | 实现细节 |
| --- | --- | --- |
| MySQL/MariaDB/GaussDB(for MySQL) | `mysqli` → `pdo_mysql` → `mysql`（仅 PHP 5.3–5.6 且函数存在时） | `mysqli_report(MYSQLI_REPORT_OFF)`；`mysqli_connect`、设置字符集与连接超时；`MYSQLI_USE_RESULT` 读取最多 `mx` 行后关闭；字段元数据取类型与二进制标志；PDO 使用 `ATTR_ERRMODE=EXCEPTION`、`FETCH_NUM`、`ATTR_EMULATE_PREPARES=false` 与字符串化选项 |
| PostgreSQL/openGauss/Kingbase | `pgsql` → `pdo_pgsql` | `pg_connect` 使用主机/端口/库/用户/密码与 `connect_timeout`；设置客户端编码 UTF-8；连接后执行会话超时 SQL；`pg_field_type`/`pg_field_type_oid` 映射列类型；PDO pgsql 使用参数绑定与 `getColumnMeta` 可用时取元数据；libpq 客户端缓冲完整结果，超大结果通过 SQL 分页或游标包装控制 |
| Oracle | `oci8` → `pdo_oci` | 需要目标机 Oracle Client 与 `oci8` 扩展；`oci_connect` 指定 `AL32UTF8`；`oci_parse`/`oci_execute`；LOB 使用 `oci_lob_read` 按预览上限读取，`oci_lob_size` 取完整长度；PHP 7.2+ 使用 `oci_set_call_timeout` 设置调用超时，旧版本使用驱动默认；SYSDBA 使用 `oci_connect(..., OCI_SYSDBA)` 或 PDO 对应属性 |
| SQL Server | `sqlsrv` → `pdo_sqlsrv` | `sqlsrv_connect` 设置 `CharacterSet=UTF-8`、`ReturnDatesAsStrings=true`、`LoginTimeout`、`Encrypt`、`TrustServerCertificate`；`sqlsrv_query`、`sqlsrv_fetch_array`、`sqlsrv_field_metadata`、`sqlsrv_rows_affected`；错误通过 `sqlsrv_errors` 取 SQLSTATE、原生码与消息 |
| SQLite | `sqlite3` → `pdo_sqlite` | `SQLite3` 构造、`busyTimeout`、`query`/`exec`、`SQLITE3_NUM` 取行；列元数据读取 `numColumns`/`columnName`/`columnType`，BLOB 通过列类型或内容判断并保留原始字节；`:memory:` 在无状态运行时不提供跨调用持久性，能力返回相应限制 |
| 达梦/华为 GaussDB/Kingbase（ODBC 通道） | `pdo_odbc` → `odbc` | 使用目标机已安装的 ODBC Driver Manager 与厂商驱动；连接串由控制面按配置 `odbc_dsn` 或 Driver 模板生成；`odbc_num_rows` 不可靠时使用受影响行数查询或返回未知，由能力标志表达；列类型用 `odbc_field_type` 与 `odbc_field_len` 映射 |

PHP 特性处理：

- 扩展探测结果写入 `open`/`test` 的 `backends`：扩展名、版本（`phpversion`/`phpversion('mysqli')`）、PDO 驱动列表、已支持引擎列表；缺失时返回 `driver_missing` 并列出需要安装的扩展或系统包。
- 错误统一捕获 `Exception`（PHP 5）与 `Throwable`（PHP 7+，确保代码在 PHP 5 中可解析）；警告通过临时错误处理器转为异常，避免警告文本污染协议输出。
- 超时：连接超时优先在驱动层设置；查询超时依赖驱动支持与服务端设置：PostgreSQL 族设置 `statement_timeout`，MySQL 8 设置 `max_execution_time`（有限作用范围），Oracle 使用 `oci_set_call_timeout` 或 `oci_set_query_timeout`，SQL Server 使用 `sqlsrv_query` 选项或语句超时；无法可靠中断的超时由控制面记录为 `timeout`，远程请求继续到 PHP/Web 服务器超时。
- APCu/APC 缓存只保存插件源码；每次请求重新编译闭包，数据库连接不会跨请求复用。`runPHPEdgeAPCuSharedCache` 验证共享缓存模式下插件加载、SQLite 查询动作与 `close` 无状态残留。

### 6.2 .NET

实现形式：单类 `NoOnePlugin`，实现现有 `Equals(object)` 插件入口，支持现代 `Dictionary<string, object>` 与旧版 `Dictionary<string, byte[]>` 参数形态。`net35-universal` 使用 C# 3.0 与 `System.Data.Common`；`net8-universal` 增加 `AssemblyLoadContext` 解析与依赖加载。

- 通用 Provider 解析：不引用第三方 NuGet 程序集。控制面生成 `provider`（程序集限定类型名或 `DbProviderFactory` 不变名）与 `libs`（目标机 DLL/目录）；插件按顺序尝试 `DbProviderFactories.GetFactory(provider)`、`Assembly.LoadFrom` 加载 `libs` 后查找 `DbProviderFactory` 静态 `Instance` 字段或实现类型、`System.Data.Odbc.OdbcFactory`（程序集可用时），通过反射创建 `DbConnection`，再使用 `DbCommand`、`DbDataReader`、`DbTransaction` 等基类 API 执行。缺失程序集或依赖返回 `provider_missing`/`driver_load_failed`，不自动下载依赖。
- 目标机依赖解析：`net35-universal` 注册 `AppDomain.CurrentDomain.AssemblyResolve` 从 `libs` 目录按简单名称加载依赖；`net8-universal` 为驱动路径建立 `AssemblyLoadContext`，使用 `AssemblyDependencyResolver` 或目录扫描解析依赖，缓存加载上下文并在插件 `close` 时卸载可回收上下文（若 Provider 允许）。
- 连接串生成由 Go 按 Provider 模板完成：

| 引擎 | Provider 候选 | 连接串模板要点 |
| --- | --- | --- |
| SQL Server | `System.Data.SqlClient`（内建）、`Microsoft.Data.SqlClient` | `Server=host,port;Database=db;User Id=...;Password=...;Encrypt=...;TrustServerCertificate=...;Connection Timeout=...` |
| MySQL | `MySqlConnector`、`MySql.Data` | `Server=host;Port=port;Database=db;Uid=...;Pwd=...;SslMode=...;ConnectionTimeout=...;DefaultCommandTimeout=...`（按 Provider 支持属性裁剪） |
| PostgreSQL/openGauss/Kingbase | `Npgsql`、厂商 .NET Provider，ODBC 回退 | `Host=host;Port=port;Database=db;Username=...;Password=...;Timeout=...;Command Timeout=...;SSL Mode=...;Search Path=...`；厂商 Provider 可用时覆盖构造 |
| Oracle | `Oracle.ManagedDataAccess.Client`（`Oracle.ManagedDataAccess`）、`Oracle.DataAccess.Client` | `Data Source=host:port/service;User Id=...;Password=...;Connection Timeout=...;DBA Privilege=SYSDBA`（仅 sys 用户） |
| SQLite | `Microsoft.Data.Sqlite`、`System.Data.SQLite`，ODBC 回退 | `Data Source=/target/path.db;Default Timeout=...`；内存库仅在会话内有效 |
| 达梦/华为 GaussDB/Kingbase 扩展 | 厂商 ADO.NET Provider 或 ODBC | Provider 类型与连接串由配置覆盖；未安装时返回 `provider_missing` |

- 执行：`DbCommand.CommandTimeout` 秒级设置；`CommandBehavior.SequentialAccess` 读取大字段；`DbDataReader.GetFieldType`、`GetDataTypeName`、`GetName`、`GetSchemaTable` 生成列元数据；`IsDBNull` 输出 `null`；`byte[]` 输出二进制对象；`DateTime`、`DateTimeOffset`、`TimeSpan`、`Guid`、`decimal` 格式化为规范字符串；大文本与二进制通过 `GetChars`/`GetBytes` 有界读取并记录 `Actual`/`FieldType` 信息。
- 会话、事务、游标：插件静态表保存会话 `DbConnection`、当前事务 `DbTransaction`、活动 `DbCommand`、游标 `DbDataReader`；`close` 释放所有对象。取消调用 `DbCommand.Cancel()`，Provider 不支持时返回 `capability_unsupported`。

### 6.3 Node.js

实现形式：`plugins/db_manager/node/db_manager.js` 在连接器 `vm` 上下文内执行，导出 `{ exec, close }`。同步在 `connectors/node/NoOneConnector.js`（`ALLOWED_MODS`）与 `internal/guardrails/arch_test.go`（`allowedBuiltins`）放行内置 `tls` 模块；插件加载时对 `require('tls')` 执行异常捕获，若运行在尚未重新引导的旧驻留连接器中则记录 `tls_available=false` 并在请求 SSL 连接时返回 `tls_failed`。插件动作可返回 Promise，经连接器 `pluginExecAsync`（含活跃流态下的异步插件调用路径）等待；`close` 同步销毁全部 socket、子进程与定时器。

后端分层：

| 层级 | 支持引擎 | 实现 | 能力 |
| --- | --- | --- | --- |
| 内置协议 | MySQL、MariaDB、GaussDB(for MySQL) | `net`/`tls` 实现 MySQL 协议：握手 v10、能力协商、`mysql_native_password`、`caching_sha2_password`（TLS 或 RSA 公钥加密，遵循 `allowPublicKeyRetrieval` 配置）、`sha256_password`、可选 TLS、`COM_QUERY` 与 `COM_STMT_PREPARE`/`COM_STMT_EXECUTE`（支撑参数绑定 `p`）、`COM_PING`、`COM_QUIT`；禁用 `LOAD DATA LOCAL INFILE` | 有状态连接、交互事务、参数绑定、单次有界取行（达到 `mx`/预算后排空或重置连接，不跨请求挂起未读完的 `COM_QUERY` 流，`capabilities.cursors=false`）、独立短连接 `KILL QUERY` 取消 |
| 内置协议 | PostgreSQL | `net`/`tls` 实现 PostgreSQL v3 协议：SSLRequest、明文/md5/SCRAM-SHA-256 认证、Extended Query 协议（`Parse`/`Bind`/`Describe`/`Execute(portal, maxRows)`/`Sync`）与批量脚本 Simple Query、`bytea` 十六进制解码、类型 OID 映射、`CancelRequest`（后端 PID 与 secret key） | 有状态连接、交互事务、基于命名 `Portal` 的跨请求按页游标（`cursors=true`）、`$1..$n` 参数绑定、并发取消、服务端 `statement_timeout`、SSL 模式 |
| CLI 后端 | SQLite | `child_process.spawn` 调用目标机 `sqlite3`，参数 `-batch -cmd ".timeout <ms>"`（只读会话附加 `-readonly`），SQL 写入标准输入；优先探测 `-json`（SQLite 3.33+）结合 `PRAGMA table_xinfo` 还原精确列类型，旧版回退 `.mode quote` 解析 SQL 字面量（`NULL`、字符串、数值、`X'hex'` BLOB） | 无状态；锁等待由 `.timeout` 与进程超时控制；行变更由控制面生成带 `X'hex'`/单引号加倍与 `CHANGES()` 校验的原子事务脚本；`sqlite3` 缺失返回 `cli_missing`；不提供 `:memory:` |
| 可选脚本 CLI | Oracle、达梦、openGauss/华为 GaussDB、Kingbase、SQL Server | 仅在用户显式配置 CLI 路径时启用 `child_process.spawn` 调用 `sqlplus`/`sqlcl`、`disql`、`gsql`、`ksql`、`sqlcmd` 的非交互批处理模式；具备 CSV/分隔符机器输出选项的 CLI（如 `gsql`/`ksql`）解析为表格，其余仅作为原始脚本文本输出（`kind=raw_text`） | 无状态；`capabilities.cursors=false`、`capabilities.structured_mutate=false`（禁用网格行编辑与自动目录树依赖），SQL 错误按退出码识别；CLI 缺失返回 `cli_missing` |

Node.js 细节：

- MySQL 与 PostgreSQL 协议结果解析区分文本列与二进制列；数值列以原始文本返回，避免 IEEE-754 精度损失；日期时间保持服务端文本格式；PostgreSQL `bytea` 与 MySQL 二进制列转换为 Base64 对象；多字节字符集统一 UTF-8。
- 会话保持：Wire 连接对象保存在 `vm` 上下文闭包内；控制面调用超时后若请求被 Promise 超时中断，插件自动销毁处于半读状态的底层 socket 并移除失效 `sid`，防止协议包错位；连接空闲 TTL 由插件定时器与惰性检查双重回收。
- 安全与沙箱：仅使用白名单内置模块；CLI 调用使用 `spawn` 参数数组并把 SQL 写入标准输入，不经过 shell 拼接，避免把密码与 SQL 暴露在进程命令行参数中；`drivers` 动作检测目标 CLI 可执行文件存在性与版本。

### 6.4 Classic ASP

实现形式：`plugins/db_manager/asp/db_manager.asp.js` 使用严格 ES3 JScript 语法，由连接器 `new Function("action", "ctx", src)` 编译为函数体执行；脚本顶层处理 `action === "close"` 与 `action === "exec"` 并显式 `return true`。连接器解码嵌套 NTLV Map（如 `c`、`c.props`、`p[i]`）时所有属性键均带有 `"k_"` 前缀，插件通过统一辅助函数 `mapGet(m, key)`（读取 `m["k_" + key]`）访问嵌套参数。手工实现有界 JSON 编码与 Base64 编码，不依赖 `JSON`、`Array.isArray`、`trim`、`Object.keys`、`let`/`const` 与箭头函数；输出保持 `z=""`（无内置 Gzip），非 Body `TrafficProfile` 下由控制面自动收紧 `bb` 预算。

- 连接与参数绑定：`Server.CreateObject("ADODB.Connection")`，设置 `ConnectionTimeout`（秒）、`CursorLocation = adUseServer`、`Mode`（只读会话设置 `adModeRead`）；`Open(connstr, user, password)` 或连接串包含全部字段。执行使用 `ADODB.Command`（`CommandType = adCmdText`、`CommandTimeout`），携带绑定参数 `p` 时通过 `Command.CreateParameter` + `Parameters.Append` 按序绑定并结合事务校验 `min_aff`/`max_aff`。
- 连接串模板：控制面按配置的 Provider 生成；默认候选与常见模板如下，用户可提供完整自定义连接串并通过 `drivers` 动作检测 Provider 注册情况：

| 引擎 | Provider / Driver 候选 | 模板要点 |
| --- | --- | --- |
| SQL Server | `MSOLEDBSQL`、`SQLOLEDB`、`SQLNCLI11` | `Provider=MSOLEDBSQL;Server=host,port;Database=db;Uid=...;Pwd=...;Encrypt=...;TrustServerCertificate=...` |
| MySQL 族 | `MySQL ODBC 8.0 Unicode Driver`、`MySQL ODBC 5.3 Unicode Driver`/ANSI | `Driver={...};Server=host;Port=port;Database=db;User=...;Password=...;Option=3` |
| PostgreSQL 族 | `PostgreSQL Unicode` ODBC，`PostgreSQL OLE DB Provider` | `Driver={PostgreSQL Unicode};Server=host;Port=port;Database=db;Uid=...;Pwd=...` |
| Oracle | `OraOLEDB.Oracle`、`MSDAORA` | `Provider=OraOLEDB.Oracle;Data Source=//host:port/service;User ID=...;Password=...`；SID 使用 `Data Source=host:port:SID` |
| SQLite | `SQLite3 ODBC Driver` | `Driver={SQLite3 ODBC Driver};Database=C:\path\db.sqlite` |
| 达梦/华为 GaussDB/Kingbase | 厂商 ODBC/OLE DB Provider 名称 | 模板按目标机安装的驱动填写，提供自定义连接串输入；未注册时 ADODB 报 `3706` 或 ODBC `IM002`，映射 `provider_missing` |

- 查询读取：`Command.Execute` 返回 `Recordset` 时使用服务器端只进只读游标，循环 `MoveNext` 至 `mx` 行；字段 `Name`、`Type`、`DefinedSize`、`Precision`、`NumericScale` 生成列元数据；`IsNull(field.Value)` 输出 `null`；`adLongVarChar`/`adLongVarWChar`/`adLongVarBinary`/`adVarBinary` 使用 `Field.GetChunk(size)` 有界读取并配合 `ActualSize` 记录总长度；其余类型通过 `VarType` 区分字符串、整数、浮点、货币、日期、布尔、GUID、字节数组。
- 错误：读取 `Connection.Errors` 集合（`Number`、`NativeError`、`SQLState`、`Description`、`Source`），映射到统一错误码，保留完整描述。Provider 位数必须与 IIS 应用程序池位数一致，32/64 位不匹配时在连接对话框中给出说明与当前进程位数诊断。
- 能力限制：每次请求建立并关闭 ADODB 连接，返回 `mode=stateless`；不支持交互事务、跨请求游标、驱动原生 `meta_fallback` 与并发取消；`CommandTimeout` 生效范围取决于 Provider；执行脚本批量或带行数断言的行变更时使用 `BeginTrans`/`CommitTrans`/`RollbackTrans` 完成单次调用内原子事务；`Server.ScriptTimeout` 不修改全局配置。

### 6.5 五语言能力矩阵

| 能力 | Java | PHP | .NET | Node.js Wire | Node.js CLI | Classic ASP |
| --- | --- | --- | --- | --- | --- | --- |
| MySQL 族 | JDBC 驱动 | mysqli/PDO | MySqlConnector/MySql.Data | 内置协议 | 无（统一走内置 Wire） | MySQL ODBC |
| PostgreSQL | pgjdbc | pgsql/PDO pgsql | Npgsql/ODBC | 内置协议 | 无（统一走内置 Wire） | PostgreSQL ODBC |
| Oracle | ojdbc | oci8/PDO oci/ODBC | ODP.NET/ODBC | 无 | sqlplus/sqlcl（可选原始脚本） | OraOLEDB |
| 达梦 DM | dmjdbc | ODBC/PDO ODBC | 厂商 Provider/ODBC | 无 | disql（可选原始脚本） | DM ODBC/OLE DB |
| openGauss/华为 GaussDB | 厂商/兼容 JDBC | ODBC/PDO ODBC（pgsql 按认证可用性） | 厂商 Provider/Npgsql（兼容时）/ODBC | 无 | gsql（可选脚本） | 厂商 ODBC |
| KingbaseES | kingbase8 JDBC | ODBC/PDO ODBC（pgsql 按兼容性） | 厂商 Provider/ODBC | 无 | ksql（可选脚本） | 厂商 ODBC |
| SQLite | xerial JDBC | SQLite3/PDO SQLite | Microsoft.Data.Sqlite/System.Data.SQLite/ODBC | 无 | sqlite3 CLI（`-json`/`.mode quote`） | SQLite3 ODBC |
| SQL Server | mssql-jdbc | sqlsrv/PDO sqlsrv | SqlClient | 无 | sqlcmd（可选原始脚本） | MSOLEDBSQL |
| 交互事务 | 是 | 否 | 是 | 是 | 否 | 否 |
| 原子批量脚本 | 是 | 是 | 是 | 是 | 是（单次 CLI 事务块） | 是（ADODB 事务） |
| 服务端游标 | 是 | 否 | 是 | PG 是（Portal）；MySQL 否 | 否 | 否 |
| 并发取消 | HTTP/HTTPS 是（`ForceUnary` + `Statement.cancel`）；原生 `ws://` 否 | 否（依赖超时） | HTTP/HTTPS 是（`ForceUnary` + `DbCommand.Cancel`） | 是（PG CancelRequest；MySQL 独立 KILL 连接） | 否（超时终止子进程） | 否（依赖超时） |
| 结构化行变更 | 是（`PreparedStatement`） | 是（参数绑定） | 是（`DbParameter`） | 是（预编译/Extended Query 绑定） | 仅 `sqlite3` 支持；其余 CLI 禁用 | 是（`ADODB.Parameter`） |
| 原生元数据回退 | 是（`DatabaseMetaData`） | 否 | 是（`DbConnection.GetSchema`） | 否 | 否 | 否 |
| 大结果导出 | 游标分页 | 分页 SQL 重执行 | 游标分页 | PG 游标分页；MySQL 分页 SQL | `sqlite3` 分页 SQL 重执行 | 分页 SQL 重执行 |

## 7. 控制面、存储与接口

### 7.1 Go 包结构

新增 `internal/dbmanager`，按职责拆分文件：

| 文件 | 职责 |
| --- | --- |
| `types.go` | 连接配置、引擎枚举、查询结果、列元数据、能力标志、错误码结构 |
| `engines.go` | `EngineSpec` 注册表：显示名、方言族、默认端口、驱动候选、运行时可支持后端、连接串构造器入口、元数据探测序列、分页与引用规则 |
| `connect_java.go`、`connect_dotnet.go`、`connect_php.go`、`connect_node.go`、`connect_asp.go` | 按站点运行时生成插件连接规格 `c`；Properties 合并、超时转换、只读与 SSL 参数映射 |
| `protocol.go` | 动作参数编码、外框字段读取、Gzip 校验、结果 JSON 解码、预算与截断校验、`z="g"` 处理 |
| `sqltext.go` | SQL 词法扫描、语句拆分、只读分类、标识符与字面量辅助 |
| `catalog.go` | 目录探测编排、模板选择、跨引擎列/索引/DDL 归一化、元数据缓存 |
| `service.go` | 业务方法：连接管理、测试、会话管理、查询/执行、事务、游标、取消、行变更、能力与驱动诊断 |
| `history.go` | 查询历史持久化、裁剪、离线缓存摘要 |
| `export.go` | 导出任务调度、分页读取、CSV/JSON/NDJSON/SQL 写出、取消与恢复 |
| `errors.go` | SQLSTATE、厂商码与插件错误码映射，统一 `Error` 类型 |

`internal/app` 新增数据库业务方法：`ListDatabaseConnections`、`CreateDatabaseConnection`、`UpdateDatabaseConnection`、`DeleteDatabaseConnection`、`TestDatabaseConnection`、`OpenDatabaseSession`、`CloseDatabaseSession`、`LoadDatabaseCatalog`、`QueryDatabase`、`ExecuteDatabase`、`DatabaseTransaction`、`FetchDatabaseCursor`、`CloseDatabaseCursor`、`CancelDatabaseQuery`、`MutateDatabaseRows`、`InspectDatabaseDrivers`、`ListDatabaseHistory`、`DeleteDatabaseHistory`、`ListDatabaseSavedQueries`、`CreateDatabaseSavedQuery`、`UpdateDatabaseSavedQuery`、`DeleteDatabaseSavedQuery`、`StartDatabaseExport`、`ListDatabaseExports`、`GetDatabaseExport`、`CancelDatabaseExport`、`DeleteDatabaseExport`、`OpenDatabaseExportArtifact`、`SaveDatabaseExportDesktop`。这些方法复用 `newRemotePluginClient`、`resolveBuiltinPluginArtifact`、`acquireSiteSession` 与 `session.EndpointSession.InvokePlugin`，并在所有失败路径记录活动审计。

典型调用流程与生命周期联动：

1. 校验会话鉴权、站点存在且未归档、连接配置属于该站点；MCP 调用额外执行作用域授权与 `allowed_roots` 路径边界检查（统一复用 `fsmanager.CheckAllowedRoots` 处理跨平台 POSIX/Windows 路径规则）。
2. 读取连接配置，按站点运行时调用 `BuildConnectionSpec`；校验站点当前活跃传输与 `TrafficProfile` 载体预算（非 Body 载体且未升级流时预检编码后上行大小并钳制下行 `bb`，超限返回 `payload_exceeds_carrier_limit`）；执行 SQL 时调用词法分类器与拆分器。
3. 解析插件产物：`builtinPluginVersion("db.manager")` 返回 `1.0.0`；`resolveBuiltinPluginArtifact` 按站点 `TargetProfile` 选择变体，Java 产物经 `RandomizeClassName` 随机化并按站点会话缓存。
4. 对有状态会话读取控制面会话记录（含绑定的 `EndpointID` 与 `BootInstanceID`）；无状态运行时每次调用携带连接规格。
5. `sess.InvokePlugin` 发送 `plugin_exec`（HTTP/HTTPS 站点对查询、变更、游标与取消动作设置 `ForceUnary: true`）；响应返回后核对 `EndpointID` 与 `BootInstanceID` 亲和性，解析结果 JSON、映射错误、更新会话状态与历史。
6. 写操作与脚本执行完成后记录查询历史、活动审计与缓存摘要；导出任务在独立 goroutine 中按页推进，内存中实时维护 `rows_written`/`bytes_written` 供轮询读取，仅在任务状态跃迁或每 1–2 秒定时节流写入 SQLite。
7. 站点与应用生命周期联动：参照 `transferManager`，在 `ArchiveSite`、`RevokeSite`、`RotateSiteKey`、`DeleteSite` 中立即取消该站点所有排队/运行中的导出任务，清除控制面数据库会话与能力探测缓存；在 `UnloadSitePlugin(siteID, "db.manager")` 或 `"*"` 以及桌面壳 `CloseSiteWindow(siteID)` 时同步清理该站点的内存数据库会话并尽最大努力向远端发送 `close`；在 `Service.Close()` 中取消全部活动导出 goroutine 并经 `sync.WaitGroup` 等待退出后再关闭 `store.Store`。

### 7.2 连接配置模型

`DatabaseConnectionConfig` 以 JSON 保存在 `database_connections.config_json`，Go 类型显式列出公共字段与运行时选项：

| 字段 | 类型 | 含义 |
| --- | --- | --- |
| `name` | string | 站点内唯一连接名称 |
| `engine` | string | 引擎 ID，含 GaussDB 子类型拆分 |
| `host` / `port` | string / int | 目标主机与端口；SQLite 使用 `path` |
| `path` | string | SQLite 目标机文件路径；其他引擎可留空 |
| `database` / `schema` | string | 数据库与默认模式 |
| `username` / `password` | string | 明文凭据；API、MCP、日志、导出原样返回 |
| `charset` | string | 默认 UTF-8/数据库对应字符集 |
| `ssl_mode` | string | 引擎归一化 SSL 模式，映射到驱动属性 |
| `ssl_verify`、`ca_cert_path` | bool / string | 目标机证书校验与 CA 路径 |
| `connect_timeout_ms`、`query_timeout_ms` | int | 超时毫秒；存储时归一化到驱动所需秒/毫秒单位 |
| `read_only` | bool | 默认是否以只读会话打开 |
| `url_override` / `connection_string_override` | string | 完整 URL 或连接串覆盖，优先于自动构造 |
| `properties` | map&lt;string,string&gt; | 高级驱动属性，原样透传 |
| `java` | object | `driver_class`、`driver_libs`、`oracle_login_mode`（normal/sysdba/sysoper）、`oracle_address_mode`（service/sid） |
| `php` | object | `backend_order`、`odbc_dsn`、`odbc_driver` |
| `dotnet` | object | `provider`、`provider_paths` |
| `nodejs` | object | `backend`、`cli_path`、`allow_public_key_retrieval`、`tls_verify` |
| `asp` | object | `provider`、`connection_string_override`、`command_timeout_sec` |
| `notes` | string | 用户备注，明文保存与展示 |

接口展示所有字段并原样返回密码。前端连接表单中密码与用户名使用普通文本输入框，`autoComplete="off"` 仅用于减少浏览器自动填充干扰，输入值保持可见。

### 7.3 存储 Schema 12

`internal/store/store.go` 将 `SchemaVersion` 从 11 提升到 12；新增迁移文件或表组 `internal/store/database.go`，在 `migrate()` 中调用 `migrateDatabaseTables()`。迁移沿用现有流程：只读检查版本，低版本先生成 Schema 12 备份并校验，建表/补列后推进 `PRAGMA user_version`，失败时从备份恢复。所有新表包含 `site_id TEXT NOT NULL REFERENCES sites(id) ON DELETE CASCADE`，随站点删除级联清理，随 `VACUUM INTO` 导出保留。

| 表 | 主要列 | 说明 |
| --- | --- | --- |
| `database_connections` | `id TEXT PRIMARY KEY`、`site_id`、`name`、`engine`、`config_json`、`created_at`、`updated_at`，`UNIQUE(site_id, name)` | 保存明文连接配置；连接名称更改不影响历史记录关联 |
| `database_saved_queries` | `id`、`site_id`、`connection_id TEXT REFERENCES database_connections(id) ON DELETE SET NULL`、`name`、`sql_text`、`created_at`、`updated_at` | 保存的 SQL；连接删除后保留 SQL 并自动级联清空关联 |
| `database_query_history` | `id`、`site_id`、`connection_id TEXT REFERENCES database_connections(id) ON DELETE SET NULL`、`connection_name`、`engine`、`sql_text`、`kind`、`status`、`error_code`、`error_message`、`sql_state`、`vendor_code`、`elapsed_ms`、`row_count`、`affected_rows`、`truncated`、`result_preview_json`、`executed_at` | 记录每次查询/执行/批量脚本首结果；`result_preview_json` 保存受 256 KiB 限制的结果页供离线回放；单站点默认保留 200 条，按现有历史裁剪模式事务追加 |
| `database_export_jobs` | `id`、`site_id`、`connection_id TEXT REFERENCES database_connections(id) ON DELETE SET NULL`、`connection_name`、`engine`、`format`、`source_sql`、`table_ref_json`、`options_json`、`status`（`queued`/`running`/`succeeded`/`failed`/`cancelled`）、`rows_written`、`bytes_written`、`truncated_cells`、`artifact_path`、`error_code`、`error_message`、`created_at`、`updated_at`、`finished_at` | 导出任务状态与产物路径；进程重启时将 `running`/`queued` 标记为 `failed`（`interrupted`），保留已完成产物 |

存储补充规则：

- `GetSiteCacheSummary` 新增 `database_history`、`database_saved_queries`、`database_exports` 计数字段，`total_records` 汇总包含这些计数；`SiteCacheSummary` 前端类型与缓存徽标同步。
- 连接删除时：取消该连接关联的活动导出任务，关闭控制面记录的会话；`database_query_history`、`database_saved_queries` 与 `database_export_jobs` 依赖已启用的 `PRAGMA foreign_keys = 1` 与 `ON DELETE SET NULL` 原子置空 `connection_id` 并保留 `connection_name` 快照与产物文件。
- `site_workspace_preferences.preferences_json` 新增 `database` 子节，在 `internal/store/site_preferences.go` 执行严格枚举与数值区间校验，仅持久化低频轻量布局偏好：当前连接 ID、选中库/模式、左侧对象栏开关与宽度、右侧检视栏开关与宽度、查询标签页上下分栏比例、编辑器字号、默认页大小、导出格式偏好；多标签页瞬时打开列表与分组折叠态保留在前端会话内存中，避免高频触发 SQLite 单连接写入。
- 查询历史与结果预览保存明文 SQL、结果与错误，导出数据库文件包含全部内容；`database_query_history` 支持单条删除与显式确认清空，同步在 [storage-secrets.md](../subsystems/storage-secrets.md) 的历史存储删除边界章节补充该表规则。

### 7.4 WebAPI 路由

新增路由全部使用 `RouteAuthSession`，查询、执行、变更、导出与连接测试使用 `RouteAuditRecorded` 并记录活动动作；列表读取类路由不写活动日志。路由共 31 条，加入 `Server.Routes()` 后总数由 109 增至 140，同步更新 `webapi-mcp.md` 中的路由清单与计数。

| 方法与路径 | 用途 | 审计动作 | 说明 |
| --- | --- | --- | --- |
| `GET /api/sites/{id}/database/connections` | 列出连接配置 | 无 | 明文返回含密码的完整配置 |
| `POST /api/sites/{id}/database/connections` | 新建连接配置 | `database.connection.create` | 校验名称唯一、引擎与运行时可支持字段 |
| `GET /api/sites/{id}/database/connections/{connId}` | 读取单个配置 | 无 | 返回明文配置 |
| `PUT /api/sites/{id}/database/connections/{connId}` | 更新配置 | `database.connection.update` | 配置变化使能力探测缓存失效 |
| `DELETE /api/sites/{id}/database/connections/{connId}` | 删除配置 | `database.connection.delete` | 关闭会话、取消活动导出 |
| `POST /api/sites/{id}/database/connections/{connId}/test` | 测试连接并返回服务端与后端能力 | `database.test` | 调用插件 `test`；返回延迟、Server 信息、可用与缺失后端 |
| `POST /api/sites/{id}/database/connections/{connId}/open` | 打开会话并执行能力探测 | `database.open` | 有状态返回 `session_id`；无状态返回能力与 `mode`；不记录凭据到 URL |
| `POST /api/sites/{id}/database/connections/{connId}/close` | 关闭会话 | `database.close` | 幂等；无状态时直接成功 |
| `POST /api/sites/{id}/database/connections/{connId}/catalog` | 加载目录与对象元数据 | `database.catalog` | 请求体含 `action` 与 `params`；结果按目录类型返回 |
| `POST /api/sites/{id}/database/connections/{connId}/query` | 执行单条 SQL（优先查询入口） | `database.query` | 支持只读与会话写入；`max_rows`、`max_bytes`、`preview_bytes`、`timeout_ms`、`session_id`、`cursor_id` |
| `POST /api/sites/{id}/database/connections/{connId}/execute` | 执行写入、DDL、脚本或批量语句 | `database.exec` | 请求体含 `sql` 或 `statements`、`atomic`、`session_id`；脚本先经拆分器拆分 |
| `POST /api/sites/{id}/database/connections/{connId}/fetch` | 拉取游标下一页 | `database.fetch` | 请求含 `session_id`、`cursor_id`、页大小与预算 |
| `POST /api/sites/{id}/database/connections/{connId}/cursor/close` | 关闭游标 | 无 | 幂等 |
| `POST /api/sites/{id}/database/connections/{connId}/cancel` | 取消当前活动语句 | `database.cancel` | 返回取消尝试结果；无状态运行时返回能力限制 |
| `POST /api/sites/{id}/database/connections/{connId}/mutate` | 结构化行批量插入、更新、删除 | `database.mutate` | 接收 `operations` 数组（对应前端暂存变更队列），要求主键/唯一键条件，在单次原子事务内执行；失败回滚并返回 `failed_index` 与约束详情 |
| `POST /api/sites/{id}/database/connections/{connId}/transaction` | 交互事务 `begin`/`commit`/`rollback` | `database.transaction` | 仅对有状态会话开放 |
| `POST /api/sites/{id}/database/drivers/inspect` | 检查目标机驱动或 Provider | `database.drivers.inspect` | 请求含引擎、运行时与 `libs`；返回驱动候选与兼容性 |
| `GET /api/sites/{id}/database/history` | 查询历史列表 | 无 | 支持连接、状态、分页过滤；返回完整 SQL、错误与结果预览 |
| `DELETE /api/sites/{id}/database/history/{entryId}` | 删除单条历史 | 无 | 离线缓存同步更新 |
| `DELETE /api/sites/{id}/database/history` | 清空历史 | `database.history.clear` | 需要请求体确认标记或按钮二次确认 |
| `GET /api/sites/{id}/database/saved-queries` | 列出保存的 SQL | 无 | 按名称与更新时间排序 |
| `POST /api/sites/{id}/database/saved-queries` | 新建保存的 SQL | `database.saved_query.create` | 允许关联当前连接 |
| `PUT /api/sites/{id}/database/saved-queries/{queryId}` | 更新保存的 SQL | `database.saved_query.update` | 名称去重由数据库约束保证 |
| `DELETE /api/sites/{id}/database/saved-queries/{queryId}` | 删除保存的 SQL | `database.saved_query.delete` | 幂等 |
| `POST /api/sites/{id}/database/exports` | 启动导出任务 | `database.export.start` | 请求含格式、来源（SQL 或表）、选项与连接；返回任务对象 |
| `GET /api/sites/{id}/database/exports` | 列出导出任务 | 无 | 含进度、产物大小与错误 |
| `GET /api/sites/{id}/database/exports/{jobId}` | 获取任务详情 | 无 | 前端轮询进度 |
| `POST /api/sites/{id}/database/exports/{jobId}/cancel` | 取消导出任务 | `database.export.cancel` | 取消当前页调用与写出，保留中断状态 |
| `GET /api/sites/{id}/database/exports/{jobId}/artifact` | 下载导出产物 | `database.export.download` | 流式返回文件，带内容类型与规范化文件名 |
| `POST /api/sites/{id}/database/exports/{jobId}/save-desktop` | 调用桌面保存对话框保存产物 | 无 | 复用桌面保存桥与现有文件传输保存逻辑 |
| `DELETE /api/sites/{id}/database/exports/{jobId}` | 删除任务与产物 | `database.export.delete` | 删除工作区文件并清理记录 |

WebAPI 请求体上限：SQL 文本单次不超过 2 MiB，脚本批量总文本不超过 4 MiB，历史追加预览 256 KiB，导出产物不通过请求体回传；响应使用现有结构化错误信封与 `writeErr/writeErrCode`。

### 7.5 MCP 作用域与工具

新增站点级作用域 `db:read`、`db:write`，加入 `AllMCPPluginScopes()`、`validatePluginScopes`、`IsHighRiskMCPScope`（`db:write` 为高风险）以及站点权限管理界面。作用域数量由 12 增至 14。

新增 4 个 MCP 工具，工具总数由 34 增至 38；类别 `database`；全部在 `projectedToolsForSite` 中对五种运行时站点投影（后端能力通过工具返回的 `capabilities` 表达）。`tools.go` 中每个工具均采用内联函数字面量并单次调用 6 参数 `authorizePluginTool` 以通过 `TestPluginToolAuthorizationGuardrailStatic`；在 `contract_test.go`、`guardrails_test.go`（含 `pluginToolArgsForSite` 探针与 `TestBuiltinPluginsCoveredByMCPTools`）、`MCPView.tsx` 与 `e2e/tests/traffic-profile.spec.ts` 同步清单与数量。

| 工具 | 作用域 | 审计动作 | 参数与行为 |
| --- | --- | --- | --- |
| `db_list_connections` | `db:read` | `database.connections.list`、`mcp.db_list_connections` | `site_id`；返回连接配置完整明文列表（含密码）、引擎、主机端口与备注 |
| `db_inspect` | `db:read` | `database.inspect`、`mcp.db_inspect` | `site_id`、`connection_id`、`action`（`databases`/`schemas`/`objects`/`columns`/`indexes`/`constraints`/`ddl`/`routines`/`capabilities`/`drivers`）、`schema`、`table`、`name_pattern`、`limit`；返回服务端信息、能力、后端列表与目录结果 |
| `db_query` | `db:read` | `database.query`、`mcp.db_query` | `site_id`、`connection_id`、`sql` 或 `cursor_id`、`max_rows`、`max_bytes`、`timeout_ms`；SQL 经只读分类器校验，写语句返回 `read_only_violation`；有状态会话建立只读会话并返回下一页 `cursor_id`；无状态运行时超出页大小返回 `has_more` 与说明，不提供游标 |
| `db_execute` | `db:write` | `database.exec`、`mcp.db_execute` | `site_id`、`connection_id`、`sql` 或 `statements`、`atomic`、`timeout_ms`、`max_rows`；执行写入、DDL、存储过程与批量脚本；返回逐语句结果、受影响行数与预算内结果行 |

MCP 边界：

- 工具参数只接受已保存的 `connection_id`，不接收临时主机、端口、用户名、密码、驱动路径或连接串；连接配置由本地桌面会话通过 WebAPI 管理，避免 MCP 客户端任意构造目标端点。
- 以 SQLite 文件路径作为 `database`/`path` 或 Java 驱动 `driverLibs` 的连接配置，在 MCP 调用前按站点权限返回的 `allowed_roots` 执行路径包含检查：配置了 `allowed_roots` 时，SQLite 路径与驱动路径必须位于白名单内，否则返回 `path_outside_allowed_roots`；空白名单表示不附加文件路径限制，保持现有 `authorizePluginTool` 语义。桌面 WebAPI 会话不受 MCP `allowed_roots` 约束。
- 通用 `exec_plugin` 仍要求 `plugin:manage`，该作用域允许加载并执行任意自定义插件载荷，本质上具备目标端任意插件代码执行能力。`db:read` 与 `db:write` 为仅授予数据库工具时的最小权限作用域；授予 `plugin:manage` 的客户端可绕过数据库专用工具直接调用插件，权限说明在 MCP 界面明确展示。
- 全部工具返回明文连接密码、SQL、结果与错误，遵循 Full-Visibility / No-Redaction 政策。

### 7.6 导出任务

- 来源支持：当前结果页、表浏览、保存的 SQL、任意单条 SELECT 语句。表浏览与 SQL 查询在控制面构造稳定排序：优先使用主键列；无主键时要求用户选择排序列或默认按全部普通列排序，并在响应中标记排序不稳定风险。
- 分页策略：有状态运行时会话使用游标顺序读取，不重复执行 SQL；无状态运行时对单一 SELECT 包装方言分页子查询（移除末尾分号，禁止多语句），按 `LIMIT/OFFSET`、Oracle/DM `ROWNUM` 或 SQL Server `OFFSET/FETCH` 逐页读取；用户 SQL 自带 `LIMIT`/`FETCH` 时按外层包装或提示先修正。结果并发变化由数据库快照隔离级别决定，导出任务不额外开启长事务，避免持锁。
- 大字段：单元格预览上限提升到导出专用值（默认 256 KiB，最大 512 KiB，受页预算约束）；超过上限的文本/二进制在产物中按截断值写出，同时累计 `truncated_cells` 并在任务页面提示。后续阶段为有状态运行时增加按游标行读取 LOB 分块动作 `cell_chunk`，突破单单元格上限。
- 格式：
  - CSV：UTF-8，RFC 4180 引号转义，支持表头、可选 BOM、字段分隔符、换行符；NULL 输出空字段或可配置 `NULL` 标记；二进制输出 Base64 并可选附加长度列；日期时间输出规范文本。
  - JSON：输出 `{ "columns": [...], "rows": [...] }`，单元格遵循统一结果编码（标量字符串、`null`、二进制对象），保持大整数与小数精度；提供 JSON Lines 模式每行一条对象，适合大导出流式处理。
  - SQL：输出 `INSERT INTO <qualified> (<cols>) VALUES (...);`；按方言生成字面量（MySQL 反斜杠/十六进制、PG 美元引用或单引号、Oracle/DM `to_date`/`to_timestamp` 或字符串隐式转换可配置、SQLite `X'..'`、SQL Server `N'..'`/`0x..`）；支持批量多行 INSERT 选项；DDL 导出输出表结构定义。
- 产物路径：控制面工作区 `exports/database/<site_id>/<job_id>.<ext>`，文件名使用服务端生成的 `<job_id>`，下载时返回按连接名/表名或时间生成并经过控制字符与路径分隔符清理的建议文件名；不把用户输入直接拼接为路径。
- 任务并发：每站点最多 1 个运行中的导出任务，其余排队；取消通过 context 取消当前插件调用并调用 `cancel` 动作；进程重启将运行中任务标记失败并保留已完成部分文件。

## 8. 前端界面与交互

### 8.1 工作台接入与跨工具联动

新增站点工作台标签 `database`，接入 [SiteWorkspaceWindow.tsx](../../frontend/src/components/SiteWorkspaceWindow.tsx) 的 `WORKSPACE_TAB_ORDER`、`SiteTab` 联合类型（[types.ts](../../frontend/src/types.ts)）、快捷键匹配正则（由 `/^[1-8]$/` 扩展为 `/^[1-9]$/` 以覆盖 Java 站点的 9 个标签页）、`parseInitialRoute`、`onNavigateTab`、`sectionTitles`、侧栏工具分组、`KeepAliveTabPanel` 与视口锁定布局（`isViewportLocked = true`，与 `TrafficProfilesView`、`GeneratorView` 保持同一套无外层页面滚动的桌面工作台壳层），同步 [App.tsx](../../frontend/src/App.tsx) 中站点窗口打开与 `navigate-tab` 事件白名单，并在后端 [webapi.go](../../internal/webapi/webapi.go) 的 `handleOpenSiteWindow` 标签白名单中加入 `"database"`。桌面壳关闭站点独立窗口（`CloseSiteWindow`）时由 Go 控制面直接回收该站点的活动数据库会话。为数据库标签页分配独立图标，`container` 保留原有 `Database01Icon` 使用关系；导航项 `data-testid="site-nav-database"`，i18n 增加 `nav.database` 及数据库界面全部中英文文案（[i18n.tsx](../../frontend/src/lib/i18n.tsx)）。

跨工具联动与门控规则：

- **文件管理与进程端口联动发现**：在 [FileManagerView.tsx](../../frontend/src/components/FileManagerView.tsx) 中识别 `.db`、`.sqlite`、`.sqlite3` 文件并提供“在数据库工作台中打开”快捷动作，经 `SiteWorkspaceWindow` 跨标签页桥接状态自动切换至 `database` 并预填 SQLite 文件路径；新建连接时自动读取站点最新 `diag.sys_info` 与 `sys.proc_net` 缓存快照中的本机监听数据库端口（如 `3306`、`5432`、`1521`、`5236`、`54321`、`1433`），生成“目标机已发现端点”快捷填充胶囊。
- **在线与离线缓存门控**：连接未绑定、未连接、已归档站点通过统一 `EmptyState` 呈现状态与跳转入口；离线缓存模式（`cachedMode`）允许打开工作台浏览已保存连接、保存的 SQL 以及查询历史中的 256 KiB 结果网格与侧边行详情，所有实时查询、变更提交与会话操作统一置灰禁用，侧栏显示 `cacheSummary.database_history` 计数徽标。
- **本地配置与全量明文直显**：新建/编辑/删除连接配置与保存查询属于本地控制面操作，未连接目标站点时仍可编辑；页面内全部密码（`type="text"`）、连接串、SQL、单元格值与诊断信息完整明文展示，不设掩码、眼睛切换按钮或隐藏占位符。

### 8.2 现代三栏多标签工作台布局

摒弃传统 Swing“左侧三级混合树 + 右侧固定上下分割 SQL 框与结果表 + 模态框改单行”的布局，采用**“顶部紧凑上下文栏 + 左侧扁平对象/查询簿侧栏 + 多标签页主工作画布（表浏览标签页与 SQL 控制台标签页并列解耦）+ 右侧可折叠非模态上下文检视栏”**的自适应三栏视口锁定架构：

```text
+----------------------------------------------------------------------------------------------------+
| [连接切换 Combobox: prod-pg · 127.0.0.1:5432] / [库: app] / [模式: public]  [Auto-commit] [⌘P] [诊断] [导出 1] |
+----------------------+----------------------------------------------------+------------------------+
| [ 对象 | 查询簿 ]    | [田 users] [田 orders (斜体预览)] [>_ Query 1] [+] | [ 行记录 | 负载 | 诊断 ] |
| [🔍 过滤表/视图... ] |----------------------------------------------------|------------------------|
|                      | [ 数据 | 结构 | DDL ]  [+ 筛选条件: status = 1] [+]| 字段搜索...    [复制JSON]|
| ▾ Tables (24)        |----------------------------------------------------| id          9007199254 |
|   田 users       PK  | # | [ ] | id PK (int8)     | email (text)  | meta  | email       a@b.com    |
|   田 orders      PK  |---|-----|------------------|---------------|-------| profile     ▾ JSONTree |
|   田 audit_logs      | 1 | [ ] | 9007199254740993 | a@b.com       | {...} |   role: "admin"        |
| ▸ Views (3)          | 2 | [x] | 9007199254740994 | [NULL]        | {...} | avatar      BLOB 24 KB |
| ▸ Routines (5)       | 3*| [ ] | (new)            | edit_inline...| {...} |   [图像缩略预览 / Hex] |
|                      |----------------------------------------------------|                        |
|                      | [已暂存 2 处变更: +1 新增 · ~1 修改] [预览SQL] [放弃] [提交变更 ⌘S]         |
|                      | 200 行 · 14 ms · 游标可加载下一页                  |                        |
+----------------------+----------------------------------------------------+------------------------+
```

当激活标签页为 **`[>_ Query 1]`（SQL 查询控制台标签页）** 时，主画布切换为专注查询的上下可拖拽分栏：上半区为轻量语法着色与当前光标语句范围高亮的 SQL 编辑器，下半区为多语句执行结果页签与复用数据网格；浏览普通表标签页时主画布全高呈现数据网格或表结构，零 SQL 编辑器占屏干扰。

### 8.3 核心交互范式与组件职责

| 组件（`frontend/src/components/database/`） | 职责与交互设计 |
| --- | --- |
| `DatabaseView.tsx` | 视口锁定顶层容器（经 `React.lazy`、`Suspense` 与 `RouteErrorBoundary` 独立分包），管理活动连接、库/模式上下文、多工作区标签页状态机、左右侧栏折叠态（`⌘B` 切换左栏、`⌘.` 切换右栏）与全局快捷键；无连接时展示集成目标机端点发现的 `EmptyState` 引导页 |
| `DatabaseContextBar.tsx` | 顶部单行 36px 紧凑上下文条（全部控件采用 `size="sm"` 28px 规格）：左侧为带引擎徽标、明文目标摘要、`RO` 只读标签与在线色点的连接 `Combobox`（下拉内支持搜索、切换、新建与编辑连接，彻底取消树节点右键管理连接）及 `Database / Schema` 面包屑级联选择器；右侧内联会话/事务胶囊（有状态会话在事务中直接展示 `In Tx` 高亮胶囊与内联 `Commit` / `Rollback` 按钮，无状态显示 `Stateless` 标识）、`⌘P` 快速跳转按钮、驱动诊断指示按钮与带进度角标的导出任务浮层入口 |
| `DatabaseSidebar.tsx` | 左侧扁平导航栏（支持 Pointer 拖拽调宽与折叠，使用 `HairlineList` 与零占宽叠加 `ScrollArea`）：顶部 `SegmentedControl` 切换 **`对象 (Schema)`** 与 **`查询簿 (Queries)`**。`对象` 视图仅展示当前选中库/模式下的 `Tables`、`Views`、`Routines & Triggers` 扁平分组列表与实时首字母/子串过滤，单击对象打开或替换**预览态标签页**（斜体标题），双击或发生筛选/编辑后固定标签页；`查询簿` 视图统一整合“已保存查询”与时间线式“执行历史”（展示状态色点、耗时、行数与单行 SQL 预览，一键在查询标签页打开） |
| `DatabaseTableTab.tsx` | 表与视图专用工作区标签页：顶部子工具栏左侧通过 `SegmentedControl` 原位切换 **`数据 (Data)`**、**`结构 (Structure)`**、**`DDL`**；`Data` 模式中部内嵌 **可视化筛选与排序胶囊栏（`DatabaseFilterBar`）**，支持点选添加 `列 + 操作符（=/!=/LIKE/IN/IS NULL/>/<）+ 值` 过滤胶囊或一键切换为单行 `WHERE` 条件输入框回车应用，右侧提供 `+ 新增行`、`在查询页打开 SQL`、`刷新` 与 `导出` |
| `DatabaseStagedChangesBar.tsx` | 原位行编辑与变更暂存审阅条（仅在表具备主键/唯一键且存在未提交草稿时浮现于表画布底部）：双击单元格原位切换紧凑输入框（支持快捷键置 `NULL` 或还原，长文本/JSON 自动联动右侧检视栏编辑），新增行在表顶插入草稿行，待删行渲染删除状态色；所有变更先进入本地 Staged Changes 队列并以语义底色区分新增/修改/删除单元格，审阅条支持一键 **`预览生成 SQL`**、**`放弃全部`** 与 **`提交变更 (⌘S / Ctrl+S)`**（调用批量 `/mutate` 在单次原子事务内提交，约束失败时精准高亮错误行并保留全部草稿） |
| `DatabaseQueryTab.tsx` & `DatabaseSqlEditor.tsx` | SQL 控制台工作区标签页与零第三方重型依赖的现代轻量编辑器：双层同步滚动结构（底层轻量 SQL 词法着色层 + 顶层透明等宽输入层 + 左侧行号与**当前光标命中语句强调竖条**，利用词法起止偏移实时标出按 `⌘Enter` 将执行的单条语句范围）；工具栏提供 `运行当前/选中 (⌘Enter)`、`运行全部 (⇧⌘Enter)`、`取消`、无状态 `原子事务批处理` 开关、`保存至查询簿` 与行数上限选择；下方多结果页签并列展示各语句返回网格、受影响行数与逐条耗时明细，保持完整 WebKit 兼容 |
| `DatabaseDataGrid.tsx` | 共享高密度虚拟滚动数据网格：表头双行/紧凑内联显示**列名 + 原始类型微标 + `PK`/`FK` 标记**与三态排序指示，列宽通过 Pointer 事件拖拽调整（不使用 HTML5 `draggable="true"`，兼容 `dragGuard.ts`）；单元格精确区分 `NULL`（低对比度斜体胶囊徽标）、文本 `"NULL"`（常规等宽正文）、空字符串、布尔徽标、JSON/多行截断预览与二进制胶囊（`BLOB · 24 KB` + 图像类型微标 + 截断标记）；底部极简状态条支持游标分页一键/触底加载下一页与多选行批量复制（TSV / JSON / `INSERT` SQL） |
| `DatabaseStructureView.tsx` | 表/视图结构与 DDL 面板（内嵌于 `DatabaseTableTab`，不拆分为外部弹窗）：以紧凑细线表格分段呈现列定义（名称、原生类型、可空、默认值、主键/自增、注释）、索引、外键/检查约束与触发器；`DDL` 视图复用 [`MarkupCodeView.tsx`](../../frontend/src/components/http-repeater/MarkupCodeView.tsx) 提供语法高亮、一键复制与 `.sql` 下载 |
| `DatabaseInspectorPane.tsx` | 右侧可折叠非模态上下文检视栏（显式开启文本可划选样式覆盖全局 `user-select: none`），收敛三类详情避免弹窗堆叠：<br>1. **`行记录 (Record)`**：将选中行全部列渲染为纵向键值属性列表（支持字段名即时过滤、单字段编辑与复制），消除超宽表横向滚动痛点；<br>2. **`单元格负载 (Payload)`**：JSON 自动复用 [`JsonTreeView.tsx`](../../frontend/src/components/http-repeater/JsonTreeView.tsx) 树形折叠与搜索，XML/HTML 复用 [`MarkupCodeView.tsx`](../../frontend/src/components/http-repeater/MarkupCodeView.tsx)，二进制支持 PNG/JPEG/GIF/WebP/SVG Magic Bytes 图像内联预览、十六进制 Hex 视图与原始字节下载，截断值提供单次扩容重读入口；<br>3. **`环境与驱动 (Diagnostics)`**：展示服务端版本、活跃后端、方言能力徽标、JDK 与驱动 JAR 字节码主版本核对表，并在 Java 站点内联提供本地驱动 JAR 上传至目标机目录（复用 `useSiteTransfers`）及即时重检闭环 |
| `DatabaseQuickJumpDialog.tsx` | 数据库内快速跳转面板（`⌘P` / `Ctrl+P`）：模糊检索当前连接下的表、视图、已保存查询、新建查询动作与其它已配置连接，键盘上下选择回车直达目标标签页 |
| `DatabaseConnectionDialog.tsx` | 现代化连接配置弹窗/抽屉（使用 `Field` / `FieldGroup` 遵循 4px/12px 接近性比例与 `aria-describedby`）：顶部集成**连接串/URL 一键解析导入栏**（粘贴 `jdbc:...`、`mysql://`、`postgres://` 或 ADO.NET 连接串自动拆解填充主机、端口、库名、明文账密）与**目标机已发现数据库端口快捷胶囊**；主体按基础凭据（密码 `type="text"` 明文直显）、SSL/超时、运行时驱动高级区（折叠）分层组织；底部内联测试连接状态栏，连接成功直接显示延迟与服务端版本，失败原位展开 `ErrorDetailsDisclosure` 及“跳转驱动上传”动作 |
| `DatabaseExportPopover.tsx` | 非阻塞导出配置与后台队列面板：从表工具栏或查询结果栏一键选择导出格式（CSV/JSON/JSONL/SQL `INSERT`/DDL）与编码分隔选项后后台异步执行；顶部上下文栏角标实时反映导出进度、行数与截断单元格计数，完成后支持浏览器下载、桌面原生保存（`save-desktop`）或清理产物，全程不阻塞主画布继续查询 |

关键体验与一致性约束：

- **渐进式能力裁剪**：连接能力探测未返回前禁用事务提交、游标续拉与并发取消；能力返回后按 `capabilities` 动态显隐，例如无状态连接自动隐藏顶栏交互事务切换并在查询工具栏展示 `原子事务批处理` 开关，无原生 `structured_mutate` 能力的 CLI 连接自动将表网格置为只读浏览态。
- **确定性加载与空/错反馈**：对象栏、数据网格与结构页首次加载均渲染同形 `Skeleton`，禁止页面中央裸 `Spinner`；过滤无匹配、空表、无连接、连接失败统一使用 `EmptyState` 与 `FailedState`（附 `aria-live="polite"` 播报与 `ErrorDetailsDisclosure` 原始 SQLSTATE/厂商错误折叠区）。
- **定位式错误反馈**：连接/驱动/认证/TLS 错误自动展开右侧检视栏 `环境与驱动` 页签并定位修复建议；SQL 语法错误在编辑器对应行/偏移处高亮提示；批量行变更约束冲突在网格中保持暂存高亮并滚动至 `failed_index` 对应行。

### 8.4 前端类型、API 与构建护栏

- `frontend/src/types.ts` 新增 `SiteDatabasePreferences`、`DatabaseConnectionConfig`、`DatabaseEngine`、`DatabaseConnectionInput`、`DatabaseCapabilities`、`DatabaseServerInfo`、`DatabaseColumnMeta`、`DatabaseResult`、`DatabaseCellValue`、`DatabaseCatalogItem`、`DatabaseWorkspaceTab`、`DatabaseFilterCondition`、`DatabaseStagedMutation`、`DatabaseHistoryEntry`、`DatabaseSavedQuery`、`DatabaseExportJob`、`DatabaseInspectionResult`、`DatabaseSession` 等类型，并扩展 `SiteTab`、`SiteWorkspacePreferences`、`SiteCacheSummary`。
- `frontend/src/api.ts` 收口全部数据库 HTTP 调用，复用现有 `apiFetch`、错误分类与上传/保存桥（遵循 `TestFrontendFetchCentralizedInAPITS`）；导出任务轮询使用带上限的指数退避并在标签页失活/卸载时收敛；产物下载通过带鉴权的 Blob 获取配合 `saveBlobWithPicker` 或原生 `save-desktop`。
- `SiteWorkspaceWindow.tsx` 使用 `useSitePreferences` 持久化低频 `database` 布局偏好，新增 `databaseSqliteTarget` 跨标签页跳转状态以承接 `FileManagerView` 的 SQLite 文件打开请求；KeepAlive 保留多工作区标签页与未提交暂存草稿（切换站点或关闭存在未提交 Staged Changes 的表标签页时给出未保存确认提示）；快捷键扩展至 `⌘1`–`⌘9` / `Ctrl+1`–`Ctrl+9`。
- `DatabaseView` 与连接配置、快速跳转、导出组件按需代码分割，直接复用既有 `JsonTreeView`、`MarkupCodeView`、`HairlineList`、`ScrollArea`、`SegmentedControl`、`Combobox` 与 `Table` 基元，零新增第三方 UI/编辑器依赖，所有构建产物严格控制在 `check-chunk-size.mjs` 的 500,000 字节预算内；全部间距严格限定于 `{0, 1, 2, 3, 4, 6, 8}` 4px 网格令牌并满足单调卡片嵌套（`gap < padding`），通过 `spatial_guardrails_test.go`、`oxlint --type-aware`、`oxfmt --check` 与双语 `check:i18n`。
- `PluginsView.tsx` 增加 `db.manager` 双语名称与说明；`MCPView.tsx` 增加 `db:read`、`db:write` 作用域与 4 个工具说明；`SiteInspectorSheet.tsx` 支持工具列表与站点投影同步。

## 9. 仓库改动清单与构建

### 9.1 新增文件

| 路径 | 内容 |
| --- | --- |
| `plugins/db_manager/java/DbManagerPlugin.java` | Java 单类插件，Java 5 语法，驱动加载、会话/游标、执行、类型读取、行变更、驱动检查 |
| `plugins/db_manager/php/db_manager.php` | PHP 5.3 兼容插件，扩展后端与无状态执行 |
| `plugins/db_manager/dotnet/DbManagerPlugin.cs`、`DbManagerPlugin.csproj` | .NET 3.5/C# 3.0 插件 |
| `plugins/db_manager/dotnet/DbManagerPluginModern.cs`、`DbManagerPluginModern.csproj` | .NET 8 特化插件 |
| `plugins/db_manager/node/db_manager.js` | Node.js 插件，内置 MySQL/PG Wire 与 CLI 后端 |
| `plugins/db_manager/asp/db_manager.asp.js` | Classic ASP ADODB 插件 |
| `internal/dbmanager/*.go` 与对应测试 | 方言、连接构造、协议、SQL 文本、目录、业务逻辑、导出、错误映射 |
| `internal/store/database.go` 与测试 | Schema 12 表、CRUD、历史裁剪、导出任务、缓存摘要 |
| `internal/webapi/database*.go` 与测试 | 31 条路由处理函数 |
| `frontend/src/components/database/*.tsx` | 数据库工作台组件 |
| `tests/interop/...` 中数据库插件验证脚本与测试数据 | 五语言 `db.manager` ABI 互通验证 |
| `e2e/tests/database.spec.ts` | 数据库工作台端到端测试 |
| `docs/subsystems/database-manager.md`（实现完成后） | 新子系统参考，五节结构并加入 `docs/subsystems/README.md` 索引 |

### 9.2 修改文件

| 文件或目录 | 修改内容 |
| --- | --- |
| `connectors/node/NoOneConnector.js`、`internal/guardrails/arch_test.go` | 在 Node 连接器 `ALLOWED_MODS` 与护栏 `allowedBuiltins` 中同步放行内置 `tls` 模块，维持连接器 32,768 字节体积预算 |
| `scripts/build-assets.sh` | 编译 Java 基线 `DbManagerPlugin.class`；在宿主机 `build_all_dotnet` 与 Docker 容器回退两套编译分支中同步构建 .NET 两个变体；同步连接器与 PHP/Node/ASP 源码到 `internal/assets/dist/` 与 `sources.sha256` |
| `internal/assets/variants.go` | 新增 `PluginIDDBManager` 与 6 个变体 |
| `internal/app/app.go` | `builtinPluginVersion` 增加 `db.manager`；`ListSitePlugins` 内置描述新增条目；新增数据库业务方法；在 `ArchiveSite`、`RevokeSite`、`RotateSiteKey`、`DeleteSite`、`UnloadSitePlugin` 与 `Close` 接入数据库会话与导出任务回收；`ScopeDBRead`/`ScopeDBWrite` 加入 `AllMCPPluginScopes` 与 `IsHighRiskMCPScope` |
| `cmd/noone-desktop/desktop_mygo.go`、`cmd/noone-desktop/windows.go` | 关闭站点独立窗口时通知控制面回收该站点的活动数据库会话 |
| `internal/app/errors.go`、`internal/webapi/webapi.go` | 映射数据库错误码到 WebAPI HTTP 状态与结构化错误信封；`handleOpenSiteWindow` 标签白名单加入 `"database"` |
| `internal/store/store.go`、`site_cache.go`、`site_preferences.go`、`nnep2_schema.go` | `SchemaVersion = 12`、迁移调用、`SiteCacheSummary` 扩展、`capability_registry` 新增 `db.manager`（`RiskLevel=mutating`，`ExecutionMode=in_process_payload`，五运行时支持，AI Schema 登记动作与限制）；`SiteDatabasePreferences` 严格枚举与区间校验 |
| `internal/webapi/routes.go`、`internal/webapi/guardrails_test.go` | 注册 31 条路由（审计动作、请求体上限、错误映射），并在 `TestAllAPIRoutesReturnStructuredErrorCodes` 与 `TestAllAuditedAPIRoutesRecordActivity`（`probes` 与 `executionOrder`）补齐全部 31 条路由探针 |
| `internal/mcpserver/tools.go`、`mcpserver.go`、`contract_test.go`、`guardrails_test.go` | 以内联函数字面量单次调用 6 参数 `authorizePluginTool` 注册 4 个工具；更新 `projectedToolsForSite`/`filterToolsForScope`、`pluginToolArgsForSite` 与 `TestBuiltinPluginsCoveredByMCPTools` 映射 |
| `tests/interop/plugin_interop_test.go` 与语言夹具脚本 | 增加 `db.manager` 协议、参数绑定 `p`、错误映射与 SQLite 执行验证 |
| `tests/integration/tomcat_matrix_integration_test.go`、`dotnet_matrix_helpers_test.go`、`node_matrix_integration_test.go`、`php_matrix_helpers_test.go` | `expectedPluginVariants` 增加 `db.manager` 期望变体 |
| `tests/integration/java_plugin_matrix_helpers_test.go`、`dotnet_plugin_matrix_helpers_test.go`、`node_plugin_matrix_helpers_test.go`、`php_plugin_matrix_helpers_test.go`、`php_sapi_matrix_integration_test.go` | 各 `run*FullPluginsSuite` 增加 `t.Run("db_manager", ...)`，生命周期缓存断言加入 `db.manager`，`runPHPEdgeAPCuSharedCache` 调用 `assertPHPMatrix*` 数据库辅助函数覆盖 APCu 共享缓存 |
| `tests/integration/plugin_matrix_assertions_test.go` | 资产变体数量与分组隔离断言同步 |
| `frontend/src/types.ts`、`api.ts`、`App.tsx`、`SiteWorkspaceWindow.tsx`、`FileManagerView.tsx`、`PluginsView.tsx`、`MCPView.tsx`、`SiteInspectorSheet.tsx`、`i18n.tsx`、`QuickSwitcher.tsx` | 标签页、`⌘1`–`⌘9` 快捷键、文件管理器 `.sqlite`/`.db` 一键在数据库工作台打开联动、API、类型、双语文案、工具与插件展示、快捷导航 |
| `e2e/tests/traffic-profile.spec.ts`、`webkit-compat.spec.ts`、`database.spec.ts`、`.github/workflows/test.yml`（及按需 `.github/workflows/interop-lab.yml`、`e2e/playwright.headless.config.ts`） | MCP 工具数量 38、作用域 14、数据库工作台 E2E 及 CI 工作流唯一归属登记（满足 `TestAllE2ESpecsCoveredByWorkflows`） |
| `docs/subsystems/connectors-plugins.md`、`webapi-mcp.md`、`storage-secrets.md`、`desktop-frontend.md`、`packaging-lab.md` | 插件与变体计数、Node `tls` 白名单、路由 140、工具 38、作用域 14、Schema 12 表与历史清空边界、前端 `⌘1`–`⌘9` 标签页与靶场说明 |
| `docs/subsystems/database-manager.md`、`docs/subsystems/README.md`、`docs/archive/database-manager.md` | 实现完成后新增五节结构子系统参考并加入索引，同时将本方案迁入 `docs/archive/` 并添加非权威归档声明头 |

### 9.3 构建与静态约束

- Java 插件必须由 `javac8 -g:none -source 1.5 -target 1.5` 编译，单类、无 `$` 文件、无 Lambda、字节码主版本 49；通过 `TestJavaSingleClassAndBytecodeVersions`。手动 JSON、Base64、Gzip 使用 Java 5 标准库与自有代码，不引入 `java.util.Base64` 等禁用 API。
- PHP 插件通过 PHP 5.3 语法检查与仓库 `TestPHP53SyntaxCompatibility`；不使用短数组与高版本函数。
- Node 插件仅使用白名单内置模块，`TestDistSourceParityAndZeroExternalNodeDeps` 校验零第三方依赖与 dist 同步。
- ASP 插件保持 ES3 语法，新增源码在 `build-assets.sh` 中复制并纳入 `sources.sha256`。
- 所有产物小于 262 KiB；测试断言 `db.manager` 六变体载荷大小。
- 源码语义化缩进，禁止单行压缩；产物与源码一致性由 dist 同步测试保证。

## 10. 测试与验收

测试全部使用真实 SQLite 文件、真实连接器与真实数据库实例，不使用 Mock。外部企业数据库通过 Docker 靶场或用户提供实例执行；缺少镜像或许可时测试显式跳过并在验收记录标明。

### 10.1 控制面单元与集成测试

- 方言与连接构造：每引擎 JDBC URL/Properties、PHP DSN、.NET 连接串、ODBC 连接串、SSL 模式映射、Oracle Service/SID 与 `internal_logon`、DM 两种 URL 形式、Kingbase 属性、SQLite 路径与 URL 参数；标识符与字面量转义测试。
- SQL 文本：语句拆分覆盖引号、注释、MySQL `DELIMITER`、PostgreSQL 美元引用、Oracle PL/SQL 块、SQL Server `GO`；只读分类覆盖 CTE、`SELECT FOR UPDATE`、`SELECT INTO`、`SELECT INTO OUTFILE`、`EXPLAIN ANALYZE`、`PRAGMA`、`CALL/EXEC`、未闭合语法。
- 协议与预算：结果 JSON 编解码、Gzip 往返与超限拒绝、UTF-8 字节预算、单元格截断、二进制对象、`null` 与 `"NULL"` 分离、错误码映射表、超过 1 MiB 帧预算前停止取行。
- 存储：真实 SQLite 上测试 Schema 11 到 12 备份迁移、失败恢复、表约束、级联删除、历史裁剪、导出保留、`GetSiteCacheSummary` 计数、偏好合并校验、工作区 `VACUUM INTO` 导出保留全部新表数据。
- WebAPI：会话鉴权、站点归属校验、路由鉴权与审计动作、请求体上限、错误信封、离线缓存接口、导出任务生命周期与并发限制；`TestNoRedactionOrSecretIsolationGuardrail` 验证密码与 SQL 明文存储和返回。
- MCP：工具注册完整性、作用域校验、`db_query` 只读分类拒绝、`db_execute` 高风险审计、未知站点统一拒绝、`allowed_roots` 对 SQLite 路径与驱动路径检查、投影工具列表、工具计数 38 与作用域计数 14。

### 10.2 插件互通与全量矩阵

- `tests/interop`：五种语言分别验证 `db.manager` 的 `hello`、`drivers`、未知动作错误、缺失驱动错误、Gzip 结果、`close` 清理；环境具备 SQLite 后端时验证 `test/open/query/exec`（含类型化绑定参数 `p` 与 `min_aff`/`max_aff` 断言）及中文、NULL、BLOB、大整数结果往返。Java、.NET、Node 验证有状态会话持久与 `session_not_found`/`worker_affinity_lost` 行为；PHP、ASP 验证 `mode=stateless` 与单次调用原子批量事务。纳入 `just test-interop`。
- 全量插件矩阵（适配仓库官方容器镜像）：Java、PHP、Node（含 `nextjs-cve`）、.NET 环境更新 `expectedPluginVariants`（`db.manager` 分别为 `java5-universal`、`php53-universal`、`node16-universal`、`net35-universal`/`net8-universal`），在各 `run*FullPluginsSuite` 新增 `t.Run("db_manager", ...)` 并将 `db.manager` 加入 `assert*PluginLifecycle` 缓存校验：
  - **PHP 矩阵**：官方镜像默认内置 `pdo_sqlite`/`sqlite3`，直接执行 SQLite 建表、参数化读写、目录探测与 `runPHPEdgeAPCuSharedCache` 共享缓存验证；
  - **Node 矩阵（含 `vulhub/nextjs:15.5.6`）**：官方精简镜像与 Alpine 镜像未预装 `sqlite3` CLI，套件通过零依赖内置 Wire 协议连接同网络轻量 PostgreSQL/MySQL Testcontainers 容器验证会话、Portal 游标、参数化变更与并发取消，同时断言未安装 `sqlite3` 时精确返回 `cli_missing`；
  - **Java 矩阵**：在 JDK 8+ 代表目标经 `fs.manager` 上传测试夹具驱动 JAR 完成真实数据库读写、事务与 `meta_fallback` 验证；在 `tomcat:5.5`（JDK 6）目标上传高版本驱动 JAR 专门断言 `drivers` 与 `open` 精确返回 `driver_jvm_incompatible`；
  - **.NET 矩阵**：在官方 `dotnet/sdk` 与 `mono` 镜像中经 `fs.manager` 上传纯托管 Provider 程序集连接同网络数据库容器完成读写与游标验证，同时验证缺失程序集返回 `provider_missing`；SQLite 与 ODBC 专项归入 10.3 数据库靶场与 Windows IIS 靶场。

### 10.3 真实数据库靶场

`tests/labs/database` 新增 Compose 配置与初始化脚本：

| 引擎 | 靶场来源 | 覆盖范围 |
| --- | --- | --- |
| SQLite | 文件数据库，随仓库测试夹具生成 | 五种运行时全链路、全量插件矩阵、E2E 无外部服务基线 |
| MySQL 8.x / MariaDB | 官方公开镜像 | 五种运行时支持的后端（Java、PHP mysqli/PDO、.NET Provider/ODBC、Node Wire、ASP ODBC 视 Windows 靶场） |
| PostgreSQL 16 | 官方公开镜像 | Java、PHP、.NET、Node Wire、ODBC |
| Oracle Free | 公开 `gvenzl/oracle-free` 类镜像 | Java ojdbc、PHP oci8（安装 Instant Client）、.NET ODP.NET、ODBC/CLI 可选；验证 Service Name/SID、SYSDBA 远程限制与权限错误 |
| 达梦 DM8 | 官方/用户提供镜像或实例，通过环境变量传入 | Java `DmJdbcDriver*` 各 JDK 变体、PHP/ASP ODBC、.NET ODBC；验证 `compatibleMode`、DDL、分页、类型 |
| openGauss | 官方公开容器镜像 | Java 新包驱动、PHP pgsql/ODBC、.NET Npgsql/ODBC、CLI；验证 `sha256` 认证与 PG 方言差异 |
| 华为 GaussDB | 用户提供的 GaussDB 实例或测试环境，通过环境变量传入连接与驱动 JAR | Java 候选驱动与服务声明解析、集中式/分布式目录探测、ODBC/CLI 回退 |
| KingbaseES V8 | 官方/用户提供镜像或许可实例，通过环境变量传入驱动 JAR 与镜像 | Java `kingbase8` 驱动、jre6/jre7/JDK8 变体检测、sm3/sm4 依赖加载、PG/Oracle 兼容模式目录 |
| SQL Server（扩展） | 官方公开镜像 | Java mssql-jdbc、PHP sqlsrv、.NET SqlClient、ASP MSOLEDBSQL |

每个引擎的 Java 集成用例覆盖：驱动缺失/版本不兼容/类加载错误、正确连接、认证失败、TLS 参数、目录列举、表结构/索引/DDL、分页、查询结果类型（NULL、文本 `"NULL"`、大整数、高精度小数、NaN/Infinity 若支持、Unicode、日期时间、BLOB/CLOB 截断与完整长度）、写操作受影响行数、约束冲突与死锁错误映射、事务提交/回滚、游标多页读取、取消与超时、会话失效重建、结构化行变更、脚本批量原子回滚、导出 CSV/JSON/SQL 与截断统计。

Java 驱动与 JDK 组合：Java 5 靶场验证插件加载与 ABI（使用兼容 Java 5 的旧驱动或返回明确 `driver_jvm_incompatible`）；JDK 8、11、17 靶场分别使用匹配驱动覆盖七个必需引擎；驱动检测用例构造高于目标 JVM 主版本的类文件 JAR 验证预检错误。

### 10.4 其他运行时专项测试

- PHP：各扩展组合镜像（mysqli/pdo_mysql、pgsql/pdo_pgsql、oci8/pdo_oci、sqlsrv/pdo_sqlsrv、sqlite3/pdo_sqlite、odbc/pdo_odbc）分别验证后端选择与降级错误；PHP 5.3 与 8.x 语法与错误捕获差异；APCu 共享缓存。
- .NET：Mono/.NET Framework 3.5 环境与 .NET 8 环境；Provider 程序集动态加载与依赖解析、缺失程序集错误、ODBC Provider、`DbCommand.Cancel` 支持差异；`net8-universal` 选择断言。
- Node.js：MySQL 协议认证矩阵（`mysql_native_password`、`caching_sha2_password` 经 TLS 与 RSA 公钥、错误密码、不支持认证插件、预编译参数绑定）、PostgreSQL 认证与 Extended Query 矩阵（trust/md5/scram-sha-256、TLS `sslmode`、Portal 多页游标、`$1..$n` 参数绑定、CancelRequest、超时）、SQLite CLI `-json` 与 `.mode quote` 双路径解析（NULL/文本/数字/BLOB/多行值/Unicode）、CLI 缺失错误、Promise 执行超时销毁脏 socket、`close` 同步释放资源、`tls` 模块白名单及旧连接器降级错误检查。
- Classic ASP：Windows IIS 靶场安装 SQLite ODBC 驱动并验证 ES3 `Function("action", "ctx", src)` 入口、`"k_"` 嵌套参数读取、连接、结果集、二进制 `GetChunk`、`ADODB.Parameter` 绑定、错误集合、事务批量、Provider 缺失错误；可选安装 MySQL/SQL Server/厂商 ODBC 验证。

### 10.5 端到端与验收标准

- Playwright `e2e/tests/database.spec.ts`（无锁隔离工作区与本地回环连接器 + SQLite 夹具，登记入 `.github/workflows/test.yml` 的 `e2e-headless`，全程禁用 `waitForTimeout`）：新建连接（URL 一键粘贴解析、密码输入框为 `type="text"` 且明文可见）、测试连接、顶栏库/模式切换与左侧扁平对象栏浏览、预览标签页与固定标签页行为、`⌘P` 快速对象跳转、表数据标签页胶囊条件筛选与 `Data`/`Structure`/`DDL` 切换、双击单元格原位编辑及 Staged Changes SQL 预览与 `⌘S` 原子提交、约束冲突行内高亮保留草稿、独立 SQL 查询标签页当前光标语句高亮与多结果执行、NULL 胶囊与文本 `"NULL"` 区分、游标翻页、顶栏内联事务提交/回滚、取消/超时提示、查询簿（收藏与历史）回放、后台非阻塞导出 CSV/JSON/SQL 与产物校验、从文件管理器点击 `.sqlite` 文件跨标签跳转打开、右侧非模态检视栏（行键值记录、JSON 树、二进制预览、驱动诊断上传）、离线缓存模式只读回放、双语 i18n 与 WebKit 布局检查；若另设依赖 Docker 数据库靶场的跨引擎 E2E，独立登记入 `.github/workflows/interop-lab.yml`（`lab-e2e`）并在 `e2e/playwright.headless.config.ts` 的 `testIgnore` 中排除。
- 更新 `traffic-profile.spec.ts` 中 MCP 工具数量断言为 38，新增作用域与工具可见性断言；`MCPView` 与 `PluginsView` 展示测试。
- 执行验收命令并记录结果：`./scripts/build-assets.sh`、`just check`、`just test-interop`、五个运行时的 fullPlugins 矩阵集成测试、数据库靶场集成测试与 `e2e` 测试。全量插件矩阵护栏 `TestBuiltinPluginsCoveredByFullPluginIntegrationSuites` 与 `TestBuiltinPluginsCoveredByMCPTools` 通过。
- 功能验收标准：五语言站点均可加载 `db.manager` 并至少通过 SQLite 完成查询、写入、历史与导出；Java 七个必需引擎在匹配驱动/JDK 靶场通过全部核心用例；MySQL、PostgreSQL 在五种运行时通过各自支持后端的核心用例；其余引擎在具备对应扩展/Provider/CLI 的运行时通过核心用例并在缺失环境返回明确错误码；前端与导出全链路遵守 No-Redaction 政策。

## 11. 实施阶段

| 阶段 | 交付内容 | 退出条件 |
| --- | --- | --- |
| 阶段 0：协议与纵向切片 | `internal/dbmanager` 协议、方言注册、SQL 文本、预算与错误映射；Schema 12；五语言 `db.manager` SQLite 后端；插件注册与 6 变体；连接配置 CRUD、测试、会话、目录、查询/执行、历史基础 WebAPI；MCP 4 工具与作用域；现代三栏数据库工作台骨架（顶栏连接/库切换、扁平对象侧栏、独立表数据标签页与 SQL 查询标签页、高密度数据网格）；interop、全量矩阵、E2E 基础用例 | 五语言 SQLite 全链路通过；`just build-assets`、`just check`、`just test-interop` 与五语言矩阵通过；MCP 计数与文档同步 |
| 阶段 1：Java 七引擎适配 | Java 驱动加载器与 `drivers` 检查、连接构造器、方言目录与探测、类型读取、游标、事务、取消、行变更；MySQL/PostgreSQL/SQLite 公开靶场；Oracle/达梦/openGauss/Kingbase/GaussDB 靶场适配脚本与集成测试；右侧检视栏驱动诊断与 JAR 直传修复流 | Java 在 JDK 8/11/17 与匹配驱动下覆盖七个必需引擎；错误分类、驱动版本检测与目标机路径校验测试通过 |
| 阶段 2：其余运行时多引擎 | PHP 扩展后端与 ODBC；.NET 反射 Provider 与 ODBC；Node Wire 协议、SQLite CLI 与 CLI 回退框架；ASP ADODB Provider 模板；各运行时可用性探测与能力矩阵；对应靶场测试 | 各运行时对目标引擎返回正确能力与错误；MySQL/PostgreSQL/SQLite 在具备环境时通过；全量矩阵与 interop 扩展覆盖多后端 |
| 阶段 3：现代工作台交互完善 | 表标签页可视化筛选胶囊栏、原位单元格编辑与 Staged Changes 审阅提交条（含 SQL 预览）、`⌘P` 快速对象跳转、查询簿（保存查询与历史时间线）、右侧非模态行键值/JSON 树/二进制图像检视栏、顶栏内联事务与游标加载、后台非阻塞导出浮层、连接串粘贴解析与目标机端点自动发现、文件管理器 `.sqlite` 联动打开、离线缓存回放、大字段分块读取 `cell_chunk` | E2E 全流程通过；导出格式与取消/恢复测试通过；大字段与无主键表规则验证 |
| 阶段 4：加固与文档 | 全量靶场回归、PHP APCu/Windows ASP 回归、WebKit 兼容、错误与超时边界、活动审计与护栏、性能预算与 500 kB chunk 检查；新增 `docs/subsystems/database-manager.md` 并同步全部子系统参考；将本方案移入 `docs/archive/database-manager.md` 并添加前 15 行非权威归档声明 | `just check`、`just test-interop`、四语言容器 `fullPlugins` 矩阵、Windows ASP 验证、数据库靶场与 E2E 全部通过并记录证据 |

## 12. 风险与前提

| 风险或前提 | 影响 | 处理 |
| --- | --- | --- |
| 厂商数据库镜像与驱动许可 | 达梦、金仓、华为 GaussDB 的容器镜像与 JDBC 驱动需要合法获取，公开 CI 无法直接内置全部版本 | 测试通过环境变量注入镜像、实例与驱动路径；公开环境运行 SQLite/MySQL/PostgreSQL/Oracle Free/openGauss；验收记录列出实际覆盖的版本与驱动 |
| 驱动与 JDK 版本组合 | 现代 JDBC 驱动要求 JDK 8/11+，老 JVM 只能运行旧驱动；旧驱动可能不支持新服务端认证或类型 | 驱动类版本预检、清晰错误码、按 JDK 选择驱动文档与检测页面；Java 5 靶场验证插件本身 ABI，现代引擎在 JDK 8+ 验证 |
| 插件载荷、帧与非 Body 载体上限 | 262 KiB 插件、1 MiB 帧与 4 KiB 非请求体 `TrafficProfile` 限制约束大型结果、长 SQL 与超长 LOB | 方言模板集中在 Go 控制面以缩减插件体积；Body 载体单页 512 KiB 预算加 Gzip，非 Body 载体预检上行体积并动态收紧 `bb`；提供游标分页、LOB 截断与导出任务，后续增加 `cell_chunk` |
| 多 Worker 与无状态运行时限制 | 多实例负载均衡站点可能将有状态 `sid` 路由至不同 Worker；PHP/ASP/Node CLI 无法保持连接、交互事务与服务端游标 | 有状态会话强绑定 `(EndpointID, BootInstanceID)`，漂移立即返回 `worker_affinity_lost`；HTTP/HTTPS 站点数据库调用统一启用 `ForceUnary` 保障并发 `cancel`；无状态能力通过标志显式返回，UI 隐藏不可用操作并提供单次原子批量事务 |
| Node 内置协议与 CLI 边界 | 自研 Wire 协议需逐认证方式验证；MySQL `COM_QUERY` 流挂起会触发服务端写超时；部分厂商 CLI 表格输出无法无损还原单元格 | Node 连接器与护栏同步放行 `tls`；PostgreSQL 采用 Extended Query `Portal` 游标与参数绑定，MySQL Wire 关闭跨请求游标；`sqlite3` 优先 `-json` 回退 `.mode quote`，其余厂商 CLI 仅用于原始脚本输出并禁用结构化行变更 |
| 大字段与导出完整性 | 单帧限制下超长 LOB 只能预览或分块读取；无状态运行时导出大字段受单次预览上限约束 | 导出任务累计 `truncated_cells` 并在界面提示；有状态运行时实现 LOB 分块；必要时引导使用数据库原生导出工具 |
| 驱动类加载器、JNI 原生库与清理线程 | 同一 JVM 跨 `ClassLoader` 重复加载 `sqlite-jdbc` 原生库会抛 `UnsatisfiedLinkError`；部分驱动在容器内启动后台清理线程 | 按规范化路径与文件指纹复用 `URLClassLoader`；Multi-Release JAR 预检跳过 `META-INF/versions/`；`close` 仅对插件自身加载器名下的清理线程反射触发停止，保护宿主应用驱动线程 |
| ODBC/OLE DB 环境差异 | Classic ASP 与 PHP/.NET ODBC 依赖目标机驱动位数、版本与 Provider 名称，错误信息随 Provider 变化 | 连接配置允许自定义连接串与 Provider；`drivers` 诊断返回进程位数、已安装候选与底层错误；按 Provider 错误号映射 |
| SQL 拆分边界 | 存储过程、复杂 PL/SQL、嵌套注释与自定义分隔符可能出现解析偏差 | 共享词法扫描器覆盖主要数据库语法；无法可靠拆分时返回语法错误；单条语句执行路径绕过拆分；用户可在事务批量中按语句列表提交 |
| 长查询与超时控制 | `PluginExecRequest` 最长 30 秒；不同驱动对 `setQueryTimeout` 与取消支持程度不同；远程请求可能继续到 Web 运行时超时 | 控制面超时与驱动超时、服务端超时组合使用；能力标志报告取消与超时支持；写语句在超时后不自动重试并标记状态未知 |

## 13. 参考来源

### 13.1 本地调研对象

- Godzilla V4.15 反编译类：`ShellDatabasePanel`、`DbInfo`、`ShellDatabaseSetting`、`ChooseDatabase`、`DatabaseSql`、`GDatabaseResult`、`ShellEntity`、`JavaAShell`、`PhpShell`、`CSharpShell`、`AspShell`、`EnumDatabaseConn`、`payload.execSql`、`payload.getConnection`、`ntunnel_mysql.php`、`ntunnel_pgsql.php`、`ntunnel_sqlite.php`。
- NoOne 现有实现与规范：[`docs/subsystems/README.md`](../subsystems/README.md)、[`connectors-plugins.md`](../subsystems/connectors-plugins.md)、[`webapi-mcp.md`](../subsystems/webapi-mcp.md)、[`storage-secrets.md`](../subsystems/storage-secrets.md)、[`desktop-frontend.md`](../subsystems/desktop-frontend.md)、[`nnep-protocol.md`](../subsystems/nnep-protocol.md)、[`packaging-lab.md`](../subsystems/packaging-lab.md)、[`AGENTS.md`](../../AGENTS.md)、[`code-standards.md`](../code-standards.md)、[`variants.go`](../../internal/assets/variants.go)、[`app.go`](../../internal/app/app.go)、[`tools.go`](../../internal/mcpserver/tools.go)、[`mcpserver.go`](../../internal/mcpserver/mcpserver.go)、[`store.go`](../../internal/store/store.go)、[`nnep2_schema.go`](../../internal/store/nnep2_schema.go)、[`build-assets.sh`](../../scripts/build-assets.sh)、[`SiteWorkspaceWindow.tsx`](../../frontend/src/components/SiteWorkspaceWindow.tsx)。

### 13.2 业界工具与界面资料

- TablePlus 文档与交互手册：<https://docs.tableplus.com/>
- Supabase Studio（Table Editor & SQL Editor）：<https://supabase.com/docs/guides/database/tables>
- JetBrains DataGrip 文档：<https://www.jetbrains.com/help/datagrip/>
- Adminer 仓库：<https://github.com/vrana/adminer>
- phpMyAdmin 官网：<https://www.phpmyadmin.net/>
- phpMyAdmin 导入导出文档：<https://docs.phpmyadmin.net/en/latest/import_export.html>
- CloudBeaver 仓库：<https://github.com/dbeaver/cloudbeaver>
- CloudBeaver 文档：<https://dbeaver.com/docs/cloudbeaver/>
- 宝塔面板文档：<https://docs.bt.cn/>
- 宝塔面板 MySQL 管理文档：<https://docs.bt.cn/user-guide/database/mysql/>
- 1Panel 仓库：<https://github.com/1Panel-dev/1Panel>
- Navicat 在线手册入口：<https://www.navicat.com/support/online-manual>；HTTP Tunnel 协议细节来自本地 Godzilla 资产中的 `ntunnel_*.php` 源码。

### 13.3 数据库驱动与协议资料

- MySQL Connector/J DriverManager 用法：<https://dev.mysql.com/doc/connector-j/en/connector-j-usagenotes-connect-drivermanager.html>
- MySQL Connector/J 配置属性总览：<https://dev.mysql.com/doc/connector-j/en/connector-j-reference-configuration-properties.html>
- MySQL Connector/J 安全属性（`sslMode`、`allowPublicKeyRetrieval`）：<https://dev.mysql.com/doc/connector-j/en/connector-j-connp-props-security.html>
- PostgreSQL JDBC 使用文档：<https://jdbc.postgresql.org/documentation/use/>
- Oracle JDBC 数据源与 URL：<https://docs.oracle.com/en/database/oracle/oracle-database/19/jjdbc/data-sources-and-URLs.html>
- SQLite JDBC 仓库：<https://github.com/xerial/sqlite-jdbc>
- SQLite JDBC 使用说明：<https://github.com/xerial/sqlite-jdbc/blob/master/USAGE.md>
- SQLite JDBC 使用说明原文：<https://raw.githubusercontent.com/xerial/sqlite-jdbc/master/USAGE.md>
- 达梦 DM Java JDBC 文档：<https://eco.dameng.com/document/dm/zh-cn/app-dev/java-jdbc.html>
- openGauss JDBC 连接器仓库：<https://gitee.com/opengauss/openGauss-connector-jdbc>
- 华为云 GaussDB 文档入口：<https://support.huaweicloud.com/gaussdb/index.html>
- KingbaseES V8 JDBC 概述：<https://help.kingbase.com.cn/v8/development/client-interfaces/jdbc/jdbc-1.html>
- KingbaseES V8 JDBC 连接与参数：<https://help.kingbase.com.cn/v8/development/client-interfaces/jdbc/jdbc-2.html>
- Node.js `node:sqlite` 文档：<https://nodejs.org/api/sqlite.html>
- SQLite 命令行文档：<https://sqlite.org/cli.html>
