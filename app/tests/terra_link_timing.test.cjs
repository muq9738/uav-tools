'use strict';
const assert = require('node:assert/strict');
const test = require('node:test');
const fs = require('node:fs');
const path = require('node:path');

const source = fs.readFileSync(path.join(__dirname, '../web/terra-link.js'), 'utf8');
const terraLink = import('data:text/javascript;base64,' + Buffer.from(source).toString('base64'));
const createdAt = '2026-01-02T03:04:05Z';
const start = Date.parse(createdAt);
const at = seconds => new Date(start + seconds * 1000).toISOString();

test('run duration uses first creation and overall finish, with unknown legacy times', async () => {
  const { formatRunDuration } = await terraLink;
  const running = { createdAt, state: 'running', endedAt: at(2), finishedAt: at(3) };
  assert.equal(formatRunDuration(running, start + 65000), '1分钟 5秒');
  assert.equal(formatRunDuration({ createdAt, state: 'succeeded', finishedAt: at(90061) }, start), '1天 1小时 1分钟 1秒');
  assert.equal(formatRunDuration({ createdAt, state: 'failed', finishedAt: at(3600) }, start + 99999999), '1小时');
  assert.equal(formatRunDuration({ createdAt, state: 'succeeded', finishedAt: at(0.9) }), '0秒');
  for (const run of [
    { createdAt, state: 'succeeded', endedAt: at(10), updatedAt: at(100) },
    { createdAt, state: 'failed', updatedAt: at(100) },
    { state: 'running' },
    { createdAt: 'invalid', state: 'running' },
    { createdAt: '0001-01-01T00:00:00Z', state: 'running' },
    { createdAt: '0001-01-01T00:00:00Z', state: 'failed', finishedAt: at(10) },
    { createdAt, state: 'failed', finishedAt: 'invalid' },
    { createdAt, state: 'failed', finishedAt: at(-1) },
    { createdAt: at(10), state: 'running' },
  ]) assert.equal(formatRunDuration(run, start), '未知', JSON.stringify(run));
});

class Element {
  constructor(tag = 'div') {
    this.tag = tag;
    this.children = [];
    this.dataset = {};
    this.listeners = {};
    this.value = '';
    this.textContent = '';
  }
  addEventListener(type, listener) { this.listeners[type] = listener; }
  append(...nodes) { this.children.push(...nodes); }
  replaceChildren(...nodes) { this.children = nodes; }
  descendants(className) {
    return this.children.flatMap(child => [
      ...(child.className?.split(' ').includes(className) ? [child] : []),
      ...child.descendants(className),
    ]);
  }
}

function installTestDocument(t) {
  const ids = new Map();
  const previousDocument = global.document;
  global.document = {
    getElementById(id) {
      if (!ids.has(id)) ids.set(id, new Element());
      return ids.get(id);
    },
    createElement: tag => new Element(tag),
    activeElement: null,
  };
  t.after(() => {
    if (previousDocument === undefined) delete global.document;
    else global.document = previousDocument;
  });
  return ids;
}

test('takeover waits for a connection, preserves the saved choice on loss, and ignores stale refreshes', async t => {
  const { setupTerraLink } = await terraLink;
  const ids = installTestDocument(t);
  const intervals = new Map();
  t.mock.method(global, 'setInterval', (fn, ms) => { intervals.set(ms, fn); return ms; });
  t.mock.method(global, 'clearInterval', ms => intervals.delete(ms));
  t.mock.method(global, 'setTimeout', () => 0);
  let enabled = false;
  let connected = false;
  let pendingRead;
  let failRead = false;
  const writes = [];
  const settings = () => ({ enabled, connected, active: enabled && connected, webhookUrl: '' });
  const controller = setupTerraLink({ api: async (url, options) => {
    if (options?.method === 'PUT') {
      assert.equal(url, '/api/terra-link/settings');
      const patch = JSON.parse(options.body);
      writes.push(patch);
      if (patch.enabled && !connected) throw new Error('Terra 已断开');
      if (patch.enabled !== undefined) enabled = patch.enabled;
      return settings();
    }
    assert.equal(url, '/api/terra-link');
    if (failRead) throw new Error('服务不可达');
    const result = { settings: settings(), runs: [], nodes: [] };
    if (pendingRead) await pendingRead;
    return result;
  } });
  t.after(() => controller.hide());
  await controller.show();
  const toggle = ids.get('terra-link-enabled');
  const badge = ids.get('terra-link-connection');
  const tick = () => intervals.get(4000)();
  const change = checked => { toggle.checked = checked; return toggle.listeners.change({ target: toggle }); };
  assert.equal(toggle.disabled, true);
  assert.equal(badge.textContent, '未连接 DJI Terra');
  connected = true;
  await tick();
  assert.equal(toggle.disabled, false);
  assert.equal(badge.textContent, '已连接 DJI Terra');
  let resolveRead;
  pendingRead = new Promise(resolve => { resolveRead = resolve; });
  const old = tick();
  await change(true);
  resolveRead();
  await old;
  pendingRead = null;
  assert.equal(toggle.checked, true);
  assert.deepEqual(writes, [{ enabled: true }]);
  connected = false;
  await tick();
  assert.equal(badge.textContent, '未连接 DJI Terra');
  assert.match(ids.get('terra-link-mode').textContent, /暂停/);
  assert.equal(toggle.checked, true);
  assert.equal(toggle.disabled, false, 'can turn off the saved choice while disconnected');
  await change(false);
  assert.equal(toggle.disabled, true);
  failRead = true;
  await tick();
  assert.equal(badge.textContent, '连接状态未知');
  assert.equal(toggle.disabled, true);
  failRead = false;
  connected = true;
  await tick();
  assert.equal(toggle.checked, false);
  assert.equal(toggle.disabled, false);
  connected = false; // Lost after rendering, before the enable request.
  await change(true);
  assert.equal(toggle.checked, false);
  assert.equal(toggle.disabled, true);
  assert.match(ids.get('terra-link-status').textContent, /断开/);
});

test('run cards tick locally, freeze terminal durations, refresh recovery and stop on hide', async t => {
  const { setupTerraLink } = await terraLink;
  const ids = installTestDocument(t);
  let now = start;
  t.mock.method(Date, 'now', () => now);
  const intervals = new Map();
  let sequence = 0;
  t.mock.method(global, 'setInterval', (callback, ms) => {
    intervals.set(++sequence, { callback, ms });
    return sequence;
  });
  t.mock.method(global, 'clearInterval', id => intervals.delete(id));
  const tick = async ms => {
    const matches = [...intervals.values()].filter(interval => interval.ms === ms);
    assert.equal(matches.length, 1, 'one active timer for ' + ms);
    await matches[0].callback();
  };
  const running = { id: 'run', taskId: '1', name: 'active', createdAt, updatedAt: at(0), state: 'running', endedAt: at(0), nodes: {}, topology: [] };
  const failed = { ...running, id: 'failed', name: 'failed', state: 'failed', finishedAt: at(10) };
  const unknown = { ...running, id: 'unknown', name: 'unknown', state: 'succeeded' };
  let response = { settings: { enabled: true }, nodes: [], runs: [running, failed, unknown] };
  let requests = 0;
  let pendingResponse = null;
  const controller = setupTerraLink({ api: async url => {
    assert.equal(url, '/api/terra-link');
    requests++;
    if (pendingResponse) await pendingResponse;
    return structuredClone(response);
  } });
  const durations = () => ids.get('terra-link-runs').descendants('link-run-duration').map(node => node.textContent);
  await controller.show();
  assert.equal(intervals.size, 2);
  assert.deepEqual(durations(), ['已用 0秒', '总耗时 10秒', '总耗时 未知']);
  now += 2000;
  await tick(1000);
  assert.equal(requests, 1, 'duration ticks do not request the server');
  assert.deepEqual(durations(), ['已用 2秒', '总耗时 10秒', '总耗时 未知']);

  now += 2000;
  response.runs[0] = { ...running, state: 'succeeded', finishedAt: at(4) };
  await tick(4000);
  assert.deepEqual(durations(), ['总耗时 4秒', '总耗时 10秒', '总耗时 未知']);
  now += 60000;
  await tick(1000);
  assert.deepEqual(durations(), ['总耗时 4秒', '总耗时 10秒', '总耗时 未知']);

  response.runs[1] = { ...failed, state: 'running', finishedAt: undefined };
  await tick(4000);
  assert.deepEqual(durations(), ['总耗时 4秒', '已用 1分钟 4秒', '总耗时 未知']);
  ids.get('terra-link-search').value = 'failed';
  ids.get('terra-link-search').listeners.input();
  assert.deepEqual(durations(), ['已用 1分钟 4秒']);
  now += 1000;
  await tick(1000);
  assert.deepEqual(durations(), ['已用 1分钟 5秒']);
  controller.hide();
  assert.equal(intervals.size, 0);
  await controller.show();
  await controller.show();
  assert.equal(intervals.size, 2, 'reopening does not accumulate timers');
  controller.hide();
  assert.equal(intervals.size, 0);

  let resolveResponse;
  pendingResponse = new Promise(resolve => { resolveResponse = resolve; });
  const showing = controller.show();
  controller.hide();
  resolveResponse();
  await showing;
  assert.equal(intervals.size, 0, 'a delayed response cannot restart timers after hide');
});
