import { spawn } from 'node:child_process';
import { readFileSync } from 'node:fs';

const [width, height, requestedOffset] = process.argv.slice(2).map(Number);
const html = readFileSync(0, 'utf8');
const chromium = spawn('bwrap', [
  '--unshare-all', '--die-with-parent', '--clearenv',
  '--setenv', 'HOME', '/tmp', '--setenv', 'PATH', '/usr/bin',
  '--ro-bind', '/usr', '/usr', '--symlink', 'usr/lib', '/lib', '--symlink', 'usr/lib', '/lib64',
  '--ro-bind', '/etc/fonts', '/etc/fonts', '--ro-bind', '/var/cache/fontconfig', '/var/cache/fontconfig',
  '--dev', '/dev', '--proc', '/proc', '--tmpfs', '/tmp', '--', '/usr/bin/bash', '-c',
  'exec /usr/lib/chromium/chromium --headless --no-sandbox --disable-gpu --disable-dev-shm-usage --disable-background-networking --no-first-run --user-data-dir=/tmp/chromium --remote-debugging-pipe about:blank 3<&0 4>&1',
], { stdio: ['pipe', 'pipe', 'ignore'] });
chromium.on('error', () => { console.error('Could not start isolated Chromium'); process.exit(1); });
let id = 0;
let rest = '';
const pending = new Map();
const timeout = setTimeout(() => { chromium.kill(); console.error('Isolated Chromium timed out'); process.exit(1); }, 10000);
chromium.stdin.on('error', () => {});
chromium.stdout.on('data', chunk => {
  const items = (rest + chunk.toString()).split('\0');
  rest = items.pop();
  for (const item of items) {
    const message = JSON.parse(item);
    const task = pending.get(message.id);
    if (!task) continue;
    pending.delete(message.id);
    if (message.error) task.reject(new Error('Chromium rejected a demo render command'));
    else task.resolve(message.result);
  }
});
chromium.on('exit', () => {
  for (const task of pending.values()) task.reject(new Error('Isolated Chromium exited before rendering'));
});
function call(method, params = {}, sessionId) {
  const next = ++id;
  return new Promise((resolve, reject) => {
    pending.set(next, { resolve, reject });
    chromium.stdin.write(JSON.stringify({ id: next, method, params, sessionId }) + '\0');
  });
}
try {
  const { targetId } = await call('Target.createTarget', { url: 'about:blank' });
  const { sessionId } = await call('Target.attachToTarget', { targetId, flatten: true });
  const page = (method, params) => call(method, params, sessionId);
  await page('Emulation.setScriptExecutionDisabled', { value: true });
  await page('Emulation.setDeviceMetricsOverride', { width, height, deviceScaleFactor: 1, mobile: false });
  const { frameTree } = await page('Page.getFrameTree');
  const policy = "default-src 'none'; img-src data:; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'";
  const fit = 'img{max-width:100%!important;height:auto!important}table{max-width:100%!important}body{overflow-wrap:anywhere}';
  await page('Page.setDocumentContent', {
    frameId: frameTree.frame.id,
    html: `<!doctype html><meta http-equiv="Content-Security-Policy" content="${policy}"><style>${fit}</style>${html}`,
  });
  const { cssContentSize } = await page('Page.getLayoutMetrics');
  const scale = Math.min(1, width / Math.ceil(cssContentSize.width));
  const maxOffset = Math.max(0, Math.ceil(cssContentSize.height * scale) - height);
  const offset = Math.min(requestedOffset, maxOffset);
  const { data } = await page('Page.captureScreenshot', {
    format: 'png', captureBeyondViewport: true,
    clip: { x: 0, y: offset / scale, width: width / scale, height: height / scale, scale },
  });
  process.stdout.write(JSON.stringify({ offset, maxOffset, data }));
} catch (error) {
  console.error(error.message);
  process.exitCode = 1;
} finally {
  clearTimeout(timeout);
  chromium.kill();
}
