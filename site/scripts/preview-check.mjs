/**
 * 建置產物的互動驗證：起一個本機靜態伺服器 + headless Chrome（CDP），
 * 實際點擊 Tabs、Accordion、主題切換，並輸出淺色模式截圖。
 *
 * 用法：node scripts/preview-check.mjs
 * 需要：已執行 bun run build；本機有 Chrome（可用 CHROME_PATH 覆寫）。
 */
import http from 'node:http';
import { spawn } from 'node:child_process';
import { existsSync, mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import { extname, join, normalize, resolve } from 'node:path';

const ROOT = 'build';
const PORT = 5487;
const CDP_PORT = 9777;
const CHROME =
  process.env.CHROME_PATH || 'C:/Program Files/Google/Chrome/Application/chrome.exe';
const OUT = 'shots/light-1440.png';
const PROFILE = resolve('.taste-skill/chrome-verify');
mkdirSync(PROFILE, { recursive: true });

const MIME = {
  '.html': 'text/html; charset=utf-8',
  '.js': 'text/javascript',
  '.css': 'text/css',
  '.svg': 'image/svg+xml',
  '.png': 'image/png',
  '.jpg': 'image/jpeg',
  '.json': 'application/json',
  '.woff2': 'font/woff2'
};

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

const server = http.createServer((req, res) => {
  let path = decodeURIComponent(new URL(req.url, 'http://localhost').pathname);
  if (path === '/') path = '/index.html';
  const file = normalize(join(ROOT, path));
  try {
    const data = readFileSync(file);
    res.setHeader('content-type', MIME[extname(file)] ?? 'application/octet-stream');
    res.end(data);
  } catch {
    res.statusCode = 404;
    res.end('not found');
  }
});
await new Promise((r) => server.listen(PORT, '127.0.0.1', r));

const errors = [];
let chrome;
let ws;
try {
  chrome = spawn(
    CHROME,
    [
      '--headless=new',
      `--remote-debugging-port=${CDP_PORT}`,
      `--user-data-dir=${PROFILE}`,
      '--no-first-run',
      '--no-default-browser-check',
      '--disable-gpu',
      '--hide-scrollbars',
      'about:blank'
    ],
    { stdio: 'ignore' }
  );

  // 等 CDP 就緒
  let version;
  for (let i = 0; i < 50; i++) {
    try {
      version = await (await fetch(`http://127.0.0.1:${CDP_PORT}/json/version`)).json();
      break;
    } catch {
      await sleep(200);
    }
  }
  if (!version) throw new Error('Chrome CDP 沒有起來');

  const url = `http://127.0.0.1:${PORT}/`;
  const tab = await (
    await fetch(`http://127.0.0.1:${CDP_PORT}/json/new?${encodeURIComponent(url)}`, {
      method: 'PUT'
    })
  ).json();

  ws = new WebSocket(tab.webSocketDebuggerUrl);
  await new Promise((resolve, reject) => {
    ws.onopen = resolve;
    ws.onerror = reject;
  });

  let nextId = 0;
  const pending = new Map();
  ws.onmessage = (event) => {
    const msg = JSON.parse(event.data);
    if (msg.id && pending.has(msg.id)) {
      pending.get(msg.id)(msg);
      pending.delete(msg.id);
      return;
    }
    if (msg.method === 'Runtime.exceptionThrown') {
      errors.push(msg.params.exceptionDetails?.text ?? 'exception');
    }
    if (msg.method === 'Log.entryAdded' && msg.params.entry.level === 'error') {
      errors.push(msg.params.entry.text);
    }
    if (
      msg.method === 'Runtime.consoleAPICalled' &&
      msg.params.type === 'error'
    ) {
      errors.push(msg.params.args.map((a) => a.value ?? a.description).join(' '));
    }
  };
  const send = (method, params = {}) =>
    new Promise((resolve) => {
      const id = ++nextId;
      pending.set(id, resolve);
      ws.send(JSON.stringify({ id, method, params }));
    });
  const evaluate = async (expression) => {
    const res = await send('Runtime.evaluate', {
      expression,
      returnByValue: true,
      awaitPromise: true
    });
    return res.result?.result?.value;
  };

  await send('Page.enable');
  await send('Runtime.enable');
  await send('Log.enable');
  await send('Emulation.setDeviceMetricsOverride', {
    width: 1440,
    height: 900,
    deviceScaleFactor: 1,
    mobile: false
  });
  await send('Page.navigate', { url });
  await sleep(1800);

  const showcaseTabs = await evaluate("document.querySelectorAll('#showcase [role=\"tab\"]').length");
  const installTabs = await evaluate("document.querySelectorAll('#install [role=\"tab\"]').length");

  // Tabs：點第二個 Showcase 分頁，等轉場後檢查面板內容
  await evaluate("document.querySelectorAll('#showcase [role=\"tab\"]')[1].click()");
  await sleep(400);
  const tabSwitch = await evaluate(`(() => {
    const panels = [...document.querySelectorAll('#showcase [role="tabpanel"]')];
    const visible = panels.find((p) => !p.hidden && p.offsetHeight > 0);
    return visible ? visible.textContent.includes('拼圖盾') : false;
  })()`);

  // Tabs：切到第四個 Showcase 分頁（輸出圖卡）確認 SVG 載入
  await evaluate("document.querySelectorAll('#showcase [role=\"tab\"]')[3].click()");
  await sleep(400);
  const imageTabOk = await evaluate(`(() => {
    const img = document.querySelector('#showcase [role="tabpanel"]:not([hidden]) img');
    return Boolean(img && img.complete && img.naturalWidth > 0);
  })()`);
  await evaluate("document.querySelectorAll('#showcase [role=\"tab\"]')[0].click()");
  await sleep(250);

  // Accordion：點第一個問題，檢查展開
  await evaluate("document.querySelector('#faq button[aria-expanded]').click()");
  await sleep(400);
  const accordionOpen = await evaluate(`(() => {
    const trigger = document.querySelector('#faq button[aria-expanded]');
    const expanded = trigger?.getAttribute('aria-expanded');
    const openEls = [...document.querySelectorAll('#faq [data-state="open"]')].map((el) => ({
      tag: el.tagName,
      h: Math.round(el.getBoundingClientRect().height),
      role: el.getAttribute('role')
    }));
    const region = document.querySelector('#faq [role="region"]');
    return {
      ok: expanded === 'true' && (region ? region.getBoundingClientRect().height > 0 : openEls.length > 0),
      expanded,
      openEls,
      regionH: region ? Math.round(region.getBoundingClientRect().height) : null
    };
  })()`);

  // 分享圖：深色首屏 1200×630（og:image），在切換主題前捕捉
  await send('Emulation.setDeviceMetricsOverride', {
    width: 1200,
    height: 630,
    deviceScaleFactor: 1,
    mobile: false
  });
  await sleep(250);
  const share = await send('Page.captureScreenshot', {
    format: 'jpeg',
    quality: 90,
    clip: { x: 0, y: 0, width: 1200, height: 630, scale: 1 }
  });
  writeFileSync('shots/share.jpg', Buffer.from(share.result.data, 'base64'));
  await send('Emulation.setDeviceMetricsOverride', {
    width: 1440,
    height: 900,
    deviceScaleFactor: 1,
    mobile: false
  });

  // 主題切換：切到淺色，確認 html 不再有 .dark 且 theme-color 同步更新
  await evaluate("document.querySelector('button[aria-label^=\"切換\"]').click()");
  await sleep(300);
  const lightTheme = await evaluate(`
    !document.documentElement.classList.contains('dark') &&
    document.querySelector('meta[name="theme-color"]')?.getAttribute('content') === '#fafafa'
  `);

  // 淺色模式全頁截圖
  const shot = await send('Page.captureScreenshot', {
    format: 'png',
    captureBeyondViewport: true
  });
  mkdirSync('shots', { recursive: true });
  writeFileSync(OUT, Buffer.from(shot.result.data, 'base64'));
  writeFileSync('static/share.jpg', Buffer.from(share.result.data, 'base64'));

  console.log(
    JSON.stringify(
      {
        showcaseTabs,
        installTabs,
        tabSwitch,
        imageTabOk,
        accordionOpen,
        lightTheme,
        consoleErrors: errors,
        screenshot: OUT,
        share: 'static/share.jpg'
      },
      null,
      2
    )
  );

  if (
    !(
      showcaseTabs === 4 &&
      installTabs === 3 &&
      tabSwitch &&
      imageTabOk &&
      accordionOpen?.ok &&
      lightTheme &&
      errors.length === 0
    )
  ) {
    process.exitCode = 1;
  }
} finally {
  ws?.close();
  chrome?.kill();
  server.close();
}
