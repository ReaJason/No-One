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
    '复制 $1 到 Web 根目录（如 $2）。',
  ],
  [
    /^No host environment variables are required \(the site PSK is safely inlined\), and no Tomcat restart is needed\.$/,
    'PSK 已内联，无需环境变量或重启 Tomcat。',
  ],
  [
    /^Enter the endpoint URL in NoOne Control \(e\.g\., (`[^`]+`) or (`[^`]+`)\) and click "Test Connection" or "Save & Enter Site"\.$/,
    '点击「配对目标 URL」填写接入地址（如 $1 或 $2），测试连接后「保存并进入站点」。',
  ],
  [
    /^When rotating keys, overwrite the old file with the newly generated (`[^`]+`) to take effect immediately\.$/,
    '轮换密钥时覆盖 $1 即生效。',
  ],
  [/^Delete the deployed (`[^`]+`) file \(e\.g\., (`[^`]+`)\)\.$/, '删除已部署的 $1（如 $2）。'],
  [
    /^Tomcat will immediately stop serving the endpoint while existing application pages \(such as (`[^`]+`)\) remain completely unaffected\.$/,
    'Tomcat 立即停止响应该入口，业务页面（如 $1）不受影响。',
  ],
  // ASP.NET Core builtin
  [
    /^Add (`[^`]+`) to your ASP\.NET Core project and import (`[^`]+`)\.$/,
    '将 $1 加入项目并引入 $2。',
  ],
  [
    /^Register the middleware early in (`[^`]+`) \(after (`[^`]+`) when using a WebSocket stream profile, and before terminal endpoint routing such as (`[^`]+`) \/ (`[^`]+`)\):$/,
    '在 $1 靠前位置注册中间件（WebSocket 模板置于 $2 之后、$3 / $4 之前）：',
  ],
  [
    /^Configure the application endpoint URL and connection contract in NoOne Control\.$/,
    '点击「配对目标 URL」配置接入地址与流量模板。',
  ],
  [
    /^Remove (`[^`]+`) and (`[^`]+`) from the project, then redeploy\.$/,
    '移除 $1 与 $2 后重新部署。',
  ],
  // IIS builtin (ashx / aspx / asmx / classic asp)
  [
    /^Deploy (noone\.[a-z]+) to the IIS (?:Classic ASP )?application root\.$/,
    '部署 `$1` 到 IIS 应用根目录。',
  ],
  [
    /^Configure the (?:handler|page|SOAP endpoint|endpoint) URL and connection contract in NoOne Control\.$/,
    '点击「配对目标 URL」配置接入地址与流量模板。',
  ],
  [/^Delete (noone\.[a-z]+) from the IIS application root\.$/, '从 IIS 根目录删除 `$1`。'],
  // DotNetGen advanced
  [
    /^Upload (`[^`]+`) to a reachable directory in the target IIS web root\.$/,
    '上传 $1 到 IIS 根目录可访问路径。',
  ],
  [
    /^Send one HTTP request to (`[^`]+`) and confirm HTTP 200 with (`[^`]+`)\.$/,
    '请求 $1，确认返回 200 且含 $2。',
  ],
  [
    /^Delete (`[^`]+`) from disk immediately, then pair the site on (`[^`]+`)\.$/,
    '删除磁盘上的 $1，随后在 $2 完成「配对目标 URL」。',
  ],
  [/^Delete (`[^`]+`) if it still exists on disk\.$/, '如存在则删除磁盘上的 $1。'],
  [
    /^Use `dotnet\.container` in the site workbench to disable or remove (`[^`]+`) from memory, or recycle the IIS application pool\.$/,
    '在「容器组件」中停用或移除 $1，或回收 IIS 应用池。',
  ],
  [/^Confirm normal application traffic on (`[^`]+`) remains healthy\.$/, '确认 $1 业务流量正常。'],
  [
    /^Add the single self-contained file (`[^`]+`) to the ASP\.NET Core 8\+ host project \(includes both component and embedded (`[^`]+`) runtime\)\.$/,
    '将单文件 $1 加入 ASP.NET Core 8+ 项目（含组件与 $2 运行时）。',
  ],
  [
    /^Apply the `Registration` snippet in `Program\.cs` \/ startup configuration and build the host\.$/,
    '将「宿主注册代码」合入 `Program.cs` 并编译。',
  ],
  [
    /^Start the host and verify the NNEP\/4\.0 handshake on (`[^`]+`)\.$/,
    '启动宿主并在 $1 验证 NNEP/4.0 握手。',
  ],
  [
    /^Copy the single self-contained file (`[^`]+`) into (`[^`]+`) for dynamic IIS compilation, or compile it into a host assembly in (`[^`]+`)\.$/,
    '将 $1 放入 $2 动态编译，或编译为程序集放入 $3。',
  ],
  [
    /^Merge the `Registration` snippet into `web\.config` or `Global\.asax\.cs`\.$/,
    '将「宿主注册代码」合入 `web.config` 或 `Global.asax.cs`。',
  ],
  [/^Verify the NNEP\/4\.0 handshake on (`[^`]+`)\.$/, '在 $1 验证 NNEP/4.0 握手。'],
  [
    /^Disable or remove (`[^`]+`) at runtime via `dotnet\.container`, or remove the host registration snippet\.$/,
    '在「容器组件」中停用/移除 $1，或移除注册代码。',
  ],
  [
    /^Delete (`[^`]+`) \(and the compiled assembly if built separately\) and restart or recycle the host\.$/,
    '删除 $1（及对应程序集）并重启或回收宿主。',
  ],
  [/^Confirm normal application requests remain healthy\.$/, '确认正常请求无异常。'],
  // Node.js builtin
  [
    /^Save the generated file as (`[^`]+`) in your application root directory\.$/,
    '保存为应用根目录下的 $1。',
  ],
  [
    /^Register the middleware in your entry point:$/,
    '在入口注册中间件（容器/远程部署请监听 `0.0.0.0`）：',
  ],
  [
    /^Remove the middleware registration and generated file, then restart the application\.$/,
    '移除注册代码与文件后重启应用。',
  ],
  // PHP builtin
  [/^Deploy (`[^`]+`) to your PHP web root\.$/, '部署 $1 到 PHP 根目录。'],
  [
    /^Configure the endpoint URL \(for example (`[^`]+`)\) and connection contract in NoOne(?: Control)?\.$/,
    '点击「配对目标 URL」配置接入地址（如 $1）与流量模板。',
  ],
  [/^Delete (`[^`]+`) from the PHP web root\.$/, '从 PHP 根目录删除 $1。'],
  [/^Save the generated file as (`[^`]+`) \(for example (`[^`]+`)\)\.$/, '保存为 $1（如 $2）。'],
  [/^Register (`[^`]+`) using one of the following methods:$/, '任选方式配置 $1：'],
  [
    /^- Per-directory (`[^`]+`) \(PHP-FPM \/ CGI \/ FastCGI\):$/,
    '- 目录级 $1（PHP-FPM / CGI / FastCGI）：',
  ],
  [/^- Global (`[^`]+`) \(all SAPI\):$/, '- 全局 $1（所有 SAPI）：'],
  [/^- Apache (`[^`]+`) \(mod_php\):$/, '- Apache $1（mod_php）：'],
  [
    /^Remove the (`[^`]+`) directive from (`[^`]+`), (`[^`]+`), or (`[^`]+`) \(wait for (`[^`]+`) or reload PHP-FPM \/ Apache\)\.$/,
    '从 $2、$3 或 $4 移除 $1（待 $5 过期或重载服务）。',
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
