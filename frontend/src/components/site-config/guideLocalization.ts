export type GuideLocale = 'en' | 'zh';

const HEADING_ZH_MAP: Readonly<Record<string, string>> = {
  'Java (Tomcat 9 / Tomcat 10) Deployment Guide': 'Java（Tomcat 9 / Tomcat 10）部署指南',
  'Java JSPX (Tomcat 9 / Tomcat 10) Deployment Guide': 'Java JSPX（Tomcat 9 / Tomcat 10）部署指南',
  'Java Rollback Guide': 'Java 回滚指南',
  'Java JSPX Rollback Guide': 'Java JSPX 回滚指南',
  'ASP.NET Core Deployment Guide': 'ASP.NET Core 部署指南',
  'ASP.NET Core Rollback Guide': 'ASP.NET Core 回滚指南',
  'IIS Handler Deployment Guide': 'IIS 处理程序（ASHX）部署指南',
  'IIS Handler Rollback Guide': 'IIS 处理程序（ASHX）回滚指南',
  'IIS Web Forms Deployment Guide': 'IIS Web Forms（ASPX）部署指南',
  'IIS Web Forms Rollback Guide': 'IIS Web Forms（ASPX）回滚指南',
  'IIS SOAP Service Deployment Guide': 'IIS SOAP 服务（ASMX）部署指南',
  'IIS SOAP Service Rollback Guide': 'IIS SOAP 服务（ASMX）回滚指南',
  'Node.js (16+) Deployment Guide': 'Node.js（16+）部署指南',
  'Node.js Rollback Guide': 'Node.js 回滚指南',
  'Native `node:http`': '原生 `node:http`',
  'PHP Standalone Deployment Guide': 'PHP 单文件部署指南',
  'PHP Standalone Rollback Guide': 'PHP 单文件回滚指南',
  'PHP Auto-Prepend Deployment Guide': 'PHP 自动预加载（auto_prepend_file）部署指南',
  'PHP Auto-Prepend Rollback Guide': 'PHP 自动预加载（auto_prepend_file）回滚指南',
  'Classic ASP Deployment Guide': '经典 ASP 部署指南',
  'Classic ASP Rollback Guide': '经典 ASP 回滚指南',
};

const FIELD_LABEL_ZH_MAP: Readonly<Record<string, string>> = {
  target: '目标环境',
  packer: '打包方式',
  'component class': '组件类名',
  'injector class': '注入器类名',
  'connector class': '连接器类名',
  'url pattern': 'URL 匹配路径',
  'route pattern': '路由匹配模式',
  'http methods': 'HTTP 方法',
  registration: '宿主注册代码',
  deploy: '部署说明',
  'shell tool': '连接器协议',
  'traffic gate': '流量门控',
  'probe mode': '回显探测模式',
  'dubbo attachment': 'Dubbo 隐式参数',
};

const TEXT_PATTERN_ZH_RULES: ReadonlyArray<[RegExp, string]> = [
  // Java JSP / JSPX
  [
    /^Copy the generated (`[^`]+`) into the target web application root \(e\.g\., (`[^`]+`)\)\.$/,
    '将生成的 $1 复制到目标 Web 应用根目录（例如 $2）。',
  ],
  [
    /^No host environment variables are required \(the site PSK is safely inlined\), and no Tomcat restart is needed\.$/,
    '无需配置宿主机环境变量（站点 PSK 已内联至脚本中），也无需重启 Tomcat。',
  ],
  [
    /^Enter the endpoint URL in NoOne Control \(e\.g\., (`[^`]+`) or (`[^`]+`)\) and click "Test Connection" or "Save & Enter Site"\.$/,
    '点击右上角「配对目标 URL」填写接入地址（例如 $1 或 $2），再点击「测试连接」并「添加站点」或「保存并进入站点」。',
  ],
  [
    /^When rotating keys, overwrite the old file with the newly generated (`[^`]+`) to take effect immediately\.$/,
    '轮换密钥时，用新生成的 $1 覆盖原文件即可立即生效。',
  ],
  [
    /^Delete the deployed (`[^`]+`) file \(e\.g\., (`[^`]+`)\)\.$/,
    '删除已部署的 $1 文件（例如 $2）。',
  ],
  [
    /^Tomcat will immediately stop serving the endpoint while existing application pages \(such as (`[^`]+`)\) remain completely unaffected\.$/,
    'Tomcat 将立即停止响应该入口，原有业务页面（例如 $1）不受影响。',
  ],
  // ASP.NET Core builtin
  [
    /^Add (`[^`]+`) to your ASP\.NET Core project and import (`[^`]+`)\.$/,
    '将 $1 添加到 ASP.NET Core 项目中并引入 $2 命名空间。',
  ],
  [
    /^Register the middleware early in (`[^`]+`) \(after (`[^`]+`) when using a WebSocket stream profile, and before terminal endpoint routing such as (`[^`]+`) \/ (`[^`]+`)\):$/,
    '在 $1 中尽早注册中间件（使用 WebSocket 流量模板时需置于 $2 之后，且位于 $3 / $4 等终结路由之前）：',
  ],
  [
    /^Configure the application endpoint URL and connection contract in NoOne Control\.$/,
    '在 NoOne 中点击「配对目标 URL」配置应用接入地址与当前流量模板。',
  ],
  [
    /^Remove (`[^`]+`) and (`[^`]+`) from the project, then redeploy\.$/,
    '从项目中移除 $1 与 $2 后重新部署应用。',
  ],
  // IIS builtin (ashx / aspx / asmx / classic asp)
  [
    /^Deploy (noone\.[a-z]+) to the IIS (?:Classic ASP )?application root\.$/,
    '将 `$1` 部署到 IIS 应用根目录。',
  ],
  [
    /^Configure the (?:handler|page|SOAP endpoint|endpoint) URL and connection contract in NoOne Control\.$/,
    '在 NoOne 中点击「配对目标 URL」配置接入地址与当前流量模板。',
  ],
  [/^Delete (noone\.[a-z]+) from the IIS application root\.$/, '从 IIS 应用根目录删除 `$1`。'],
  // DotNetGen advanced
  [
    /^Upload (`[^`]+`) to a reachable directory in the target IIS web root\.$/,
    '将 $1 上传到目标 IIS 网站根目录下的可访问路径。',
  ],
  [
    /^Send one HTTP request to (`[^`]+`) and confirm HTTP 200 with (`[^`]+`)\.$/,
    '向 $1 发送一次 HTTP 请求，确认返回 HTTP 200 且响应包含 $2。',
  ],
  [
    /^Delete (`[^`]+`) from disk immediately, then pair the site on (`[^`]+`)\.$/,
    '立即从磁盘删除 $1，随后通过「配对目标 URL」在路径 $2 上完成站点配对。',
  ],
  [/^Delete (`[^`]+`) if it still exists on disk\.$/, '若磁盘上仍存在 $1，请将其删除。'],
  [
    /^Use `dotnet\.container` in the site workbench to disable or remove (`[^`]+`) from memory, or recycle the IIS application pool\.$/,
    '在站点工作台的「容器组件」页面停用或移除内存中的 $1，或回收 IIS 应用程序池。',
  ],
  [
    /^Confirm normal application traffic on (`[^`]+`) remains healthy\.$/,
    '确认路径 $1 上的正常业务流量保持健康。',
  ],
  [
    /^Add the single self-contained file (`[^`]+`) to the ASP\.NET Core 8\+ host project \(includes both component and embedded (`[^`]+`) runtime\)\.$/,
    '将自包含单文件 $1 加入 ASP.NET Core 8+ 宿主项目（内置组件与 $2 运行时）。',
  ],
  [
    /^Apply the `Registration` snippet in `Program\.cs` \/ startup configuration and build the host\.$/,
    '将上方「宿主注册代码」合入 `Program.cs` 或启动配置并编译宿主。',
  ],
  [
    /^Start the host and verify the NNEP\/4\.0 handshake on (`[^`]+`)\.$/,
    '启动宿主服务，并通过「配对目标 URL」验证路径 $1 上的 NNEP/4.0 握手。',
  ],
  [
    /^Copy the single self-contained file (`[^`]+`) into (`[^`]+`) for dynamic IIS compilation, or compile it into a host assembly in (`[^`]+`)\.$/,
    '将自包含单文件 $1 复制到 $2 由 IIS 动态编译，或编译为宿主程序集放入 $3。',
  ],
  [
    /^Merge the `Registration` snippet into `web\.config` or `Global\.asax\.cs`\.$/,
    '将上方「宿主注册代码」合入 `web.config` 或 `Global.asax.cs`。',
  ],
  [
    /^Verify the NNEP\/4\.0 handshake on (`[^`]+`)\.$/,
    '通过「配对目标 URL」验证路径 $1 上的 NNEP/4.0 握手。',
  ],
  [
    /^Disable or remove (`[^`]+`) at runtime via `dotnet\.container`, or remove the host registration snippet\.$/,
    '在站点「容器组件」页面于运行时停用或移除 $1，或移除宿主注册代码。',
  ],
  [
    /^Delete (`[^`]+`) \(and the compiled assembly if built separately\) and restart or recycle the host\.$/,
    '删除 $1（以及单独编译的程序集）并重启或回收宿主服务。',
  ],
  [/^Confirm normal application requests remain healthy\.$/, '确认应用正常请求保持健康。'],
  // Node.js builtin
  [
    /^Save the generated file as (`[^`]+`) in your application root directory\.$/,
    '将生成的文件保存为应用根目录下的 $1。',
  ],
  [
    /^Register the middleware in your entry point:$/,
    '在应用入口文件中注册中间件（容器或远程部署时请将监听地址设为 `0.0.0.0`）：',
  ],
  [
    /^Remove the middleware registration and generated file, then restart the application\.$/,
    '移除中间件注册代码与生成文件，然后重启 Node.js 应用。',
  ],
  // PHP builtin
  [/^Deploy (`[^`]+`) to your PHP web root\.$/, '将 $1 部署到 PHP 网站根目录。'],
  [
    /^Configure the endpoint URL \(for example (`[^`]+`)\) and connection contract in NoOne Control\.$/,
    '在 NoOne 中点击「配对目标 URL」配置接入地址（例如 $1）与当前流量模板。',
  ],
  [/^Delete (`[^`]+`) from the PHP web root\.$/, '从 PHP 网站根目录删除 $1。'],
  [
    /^Save the generated file as (`[^`]+`) \(for example (`[^`]+`)\)\.$/,
    '将生成的文件保存为 $1（例如 $2）。',
  ],
  [/^Register (`[^`]+`) using one of the following methods:$/, '通过以下任一方式配置 $1：'],
  [
    /^- Per-directory (`[^`]+`) \(PHP-FPM \/ CGI \/ FastCGI\):$/,
    '- 目录级 $1（适用于 PHP-FPM / CGI / FastCGI）：',
  ],
  [/^- Global (`[^`]+`) \(all SAPI\):$/, '- 全局 $1（适用于所有 SAPI）：'],
  [/^- Apache (`[^`]+`) \(mod_php\):$/, '- Apache $1（适用于 mod_php）：'],
  [
    /^Remove the (`[^`]+`) directive from (`[^`]+`), (`[^`]+`), or (`[^`]+`) \(wait for (`[^`]+`) or reload PHP-FPM \/ Apache\)\.$/,
    '从 $2、$3 或 $4 中移除 $1 指令（等待 $5 过期或重载 PHP-FPM / Apache）。',
  ],
  [/^Delete (`[^`]+`)\.$/, '删除 $1。'],
];

export function localizeGuideHeading(text: string, locale: GuideLocale): string {
  if (locale !== 'zh') return text;
  return HEADING_ZH_MAP[text] ?? text;
}

export function localizeGuideFieldLabel(label: string, locale: GuideLocale): string {
  if (locale !== 'zh') return label;
  return FIELD_LABEL_ZH_MAP[label.trim().toLowerCase()] ?? label;
}

export function localizeGuideText(text: string, locale: GuideLocale): string {
  if (locale !== 'zh') return text;
  for (const [pattern, replacement] of TEXT_PATTERN_ZH_RULES) {
    if (pattern.test(text)) {
      return text.replace(pattern, replacement);
    }
  }
  return text
    .replace(/\bNoOne Control\b/g, 'NoOne 平台')
    .replace(/`dotnet\.container`/g, '站点「容器组件」页面')
    .replace(/\bdotnet\.container\b/g, '站点「容器组件」页面')
    .replace(/"Save & Enter Site"/g, '「保存并进入站点」')
    .replace(/"Test Connection"/g, '「测试连接」');
}
