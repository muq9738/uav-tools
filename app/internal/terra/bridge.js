// DJI Terra background bridge.
//
// Run with the Node runtime bundled in DJI Terra (no extra install):
//   set ELECTRON_RUN_AS_NODE=1
//   "<Terra>\Assistant\Browser\DJIBrowser.exe" bridge.js submit --name <task> --photos <dir> --out <result.json>
//   "<Terra>\Assistant\Browser\DJIBrowser.exe" bridge.js status --name <task> --out <result.json>
//
// The bridge attaches to the running Terra main process through the Node inspector on 127.0.0.1,
// drives Terra's own renderer code (create visible-light mission, import a photo directory,
// start reconstruction, return home) without mouse, keyboard, window focus or native dialogs,
// then closes the inspector again. Result is one JSON object; `ok:false` carries the failing `stage`.
'use strict';
const http = require('http');
const crypto = require('crypto');
const fs = require('fs');
const path = require('path');
const { execFileSync } = require('child_process');

const INSPECT_PORT = 9229;

function parseArgs(argv) {
  const args = { cmd: argv[0] };
  for (let i = 1; i < argv.length; i += 2) {
    if (!argv[i].startsWith('--')) throw new Error('bad argument ' + argv[i]);
    args[argv[i].slice(2)] = argv[i + 1];
  }
  return args;
}

function terraMainPid() {
  const ps = path.join(process.env.SystemRoot || 'C:\\Windows', 'System32\\WindowsPowerShell\\v1.0\\powershell.exe');
  const out = execFileSync(ps, ['-NoProfile', '-NonInteractive', '-Command',
    "Get-CimInstance Win32_Process -Filter \"Name='DJIBrowser.exe'\" | ForEach-Object { '{0}|{1}' -f $_.ProcessId,$_.CommandLine }"],
  { encoding: 'utf8', windowsHide: true });
  for (const line of out.split(/\r?\n/)) {
    const i = line.indexOf('|');
    if (i > 0 && !line.includes('--type=')) return Number(line.slice(0, i));
  }
  throw new Error('DJI Terra 未运行：没有找到 DJIBrowser 主进程');
}

function getJSON(p) {
  return new Promise((resolve, reject) => {
    const r = http.get({ host: '127.0.0.1', port: INSPECT_PORT, path: p, timeout: 3000 }, (res) => {
      let d = '';
      res.on('data', (c) => { d += c; });
      res.on('end', () => { try { resolve(JSON.parse(d)); } catch (e) { reject(e); } });
    });
    r.on('error', reject);
    r.on('timeout', () => r.destroy(new Error('timeout')));
  });
}

function wsConnect(url) {
  return new Promise((resolve, reject) => {
    const u = new URL(url);
    const req = http.request({ host: u.hostname, port: u.port, path: u.pathname, headers: {
      Connection: 'Upgrade', Upgrade: 'websocket', 'Sec-WebSocket-Version': '13',
      'Sec-WebSocket-Key': crypto.randomBytes(16).toString('base64') } });
    req.on('upgrade', (res, sock) => {
      let buf = Buffer.alloc(0);
      const handlers = [];
      sock.on('data', (d) => {
        buf = Buffer.concat([buf, d]);
        for (;;) {
          if (buf.length < 2) return;
          let len = buf[1] & 127; let off = 2;
          if (len === 126) { if (buf.length < 4) return; len = buf.readUInt16BE(2); off = 4; } else if (len === 127) { if (buf.length < 10) return; len = Number(buf.readBigUInt64BE(2)); off = 10; }
          if (buf.length < off + len) return;
          const op = buf[0] & 15; const payload = buf.slice(off, off + len);
          buf = buf.slice(off + len);
          if (op === 1) handlers.forEach((h) => h(payload.toString('utf8')));
        }
      });
      sock.on('error', () => {});
      resolve({
        send(str) {
          const p = Buffer.from(str, 'utf8'); const mask = crypto.randomBytes(4);
          let head;
          if (p.length < 126) head = Buffer.from([0x81, 0x80 | p.length]);
          else if (p.length < 65536) { head = Buffer.alloc(4); head[0] = 0x81; head[1] = 0x80 | 126; head.writeUInt16BE(p.length, 2); } else { head = Buffer.alloc(10); head[0] = 0x81; head[1] = 0x80 | 127; head.writeBigUInt64BE(BigInt(p.length), 2); }
          const m = Buffer.alloc(p.length);
          for (let i = 0; i < p.length; i++) m[i] = p[i] ^ mask[i % 4];
          sock.write(Buffer.concat([head, mask, m]));
        },
        onMessage(h) { handlers.push(h); },
        close() { sock.destroy(); },
      });
    });
    req.on('error', reject);
    req.end();
  });
}

async function attach(pid) {
  let list = null;
  try { list = await getJSON('/json/list'); } catch (_) {
    process._debugProcess(pid);
    for (let i = 0; i < 30 && !list; i++) {
      await new Promise((r) => setTimeout(r, 300));
      try { list = await getJSON('/json/list'); } catch (_) { /* inspector not up yet */ }
    }
  }
  if (!list || !list.length) throw new Error('无法打开 Terra 调试通道');
  const ws = await wsConnect(list[0].webSocketDebuggerUrl);
  let id = 0; const pending = new Map();
  ws.onMessage((s) => { const m = JSON.parse(s); if (m.id && pending.has(m.id)) { pending.get(m.id)(m); pending.delete(m.id); } });
  const call = (method, params) => new Promise((r) => { const i = ++id; pending.set(i, r); ws.send(JSON.stringify({ id: i, method, params })); });
  const evalMain = async (expr, timeout) => {
    const r = await call('Runtime.evaluate', { expression: expr, awaitPromise: true, returnByValue: true, timeout });
    if (r.error) throw new Error(JSON.stringify(r.error));
    if (r.result.exceptionDetails) {
      const ed = r.result.exceptionDetails;
      throw new Error((ed.exception && ed.exception.description) || ed.text);
    }
    return r.result.result.value;
  };
  const owner = await evalMain('process.pid', 5000);
  if (owner !== pid) { ws.close(); throw new Error(`端口 ${INSPECT_PORT} 已被其他进程 (${owner}) 占用`); }
  return {
    // Runs `body` (async function source taking `P`) in the Terra main window renderer.
    async renderer(body, params, timeoutMs) {
      const code = `(async()=>{const P=${JSON.stringify(params)};const terraRuntime=${terraRuntime.toString()};` +
        `const R=await (${body})(P);return JSON.stringify(R)})()`;
      const expr = `(async()=>{const {webContents}=process.mainModule.require('electron');
        const all=webContents.getAllWebContents().filter(w=>!w.isDestroyed()&&w.getType()==='window');
        const w=all.find(w=>/AppFiles\\/app\\.asar\\/index\\.html/i.test(w.getURL()));
        if(!w) throw new Error('Terra 主窗口未加载');
        return await w.executeJavaScript(${JSON.stringify(code)}, true)})()`;
      return JSON.parse(await evalMain(expr, timeoutMs));
    },
    async close() {
      // Close the inspector so the debug port does not stay open; ignore the dropped reply.
      ws.send(JSON.stringify({ id: ++id, method: 'Runtime.evaluate', params: { expression: "process.mainModule.require('inspector').close()" } }));
      await new Promise((r) => setTimeout(r, 300));
      ws.close();
    },
  };
}

// ---- renderer side (runs inside Terra's page; must be self-contained) ----
function terraRuntime(P) {
  const app = document.querySelector('#app').__vue_app__;
  const store = app.config.globalProperties.$store;
  let req; window.webpackChunkpc_gs_pro_fe.push([[Symbol('jinggou')], {}, (r) => { req = r; }]);
  const findExport = (pred) => {
    for (const id of Object.keys(req.c)) {
      const ex = req.c[id] && req.c[id].exports; if (!ex) continue;
      for (const k of Object.keys(ex)) { let v; try { v = ex[k]; } catch (e) { continue; } if (v && typeof v === 'object' && pred(v)) return v; }
    }
    throw new Error('Terra 版本不受支持：缺少内部模块');
  };
  const dialogs = findExport((v) => typeof v.getPathExtra === 'function' && typeof v.saveAs === 'function');
  const dirs = findExport((v) => typeof v.getCurrentMissionLocalDir === 'function');
  const codes = findExport((v) => v.mappingStatusCode && v.missionNameReg).mappingStatusCode;
  const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
  const comps = () => {
    const list = []; const seen = new Set();
    const walk = (vn, d) => {
      if (!vn || d > 80) return;
      if (vn.component) { const c = vn.component; if (!seen.has(c.uid)) { seen.add(c.uid); list.push(c); } walk(c.subTree, d + 1); return; }
      if (Array.isArray(vn.children)) vn.children.forEach((ch) => walk(ch, d));
    };
    walk(app._container._vnode, 0);
    return list;
  };
  const byMethod = (m, pred) => comps().find((c) => c.type.methods && typeof c.type.methods[m] === 'function' && (!pred || pred(c)));
  const waitFor = async (fn, ms, step) => {
    const t0 = Date.now();
    for (;;) { let v; try { v = fn(); } catch (e) { v = undefined; } if (v) return v; if (Date.now() - t0 > ms) return null; await sleep(step || 300); }
  };
  const pops = () => store.state.prompt.popConfigList.concat(store.state.prompt.popWindowConfig ? [store.state.prompt.popWindowConfig] : []);
  const popText = () => pops().map((p) => {
    const t = (k) => (typeof k === 'string' && app.config.globalProperties.$t ? app.config.globalProperties.$t(k) : k);
    const body = typeof p.body === 'string' ? p.body : (p.body && p.body.content);
    return [t(p.header && p.header.text), t(body)].filter(Boolean).join('：');
  });
  const statusName = (s) => Object.keys(codes).find((k) => codes[k] === s) || String(s);
  const curType = () => { const c = byMethod('upMissionTypeChange'); return c ? c.data.curMissionType : null; };
  const atHome = () => curType() === 0 && !!byMethod('chooseMissionType');
  const findMission = (name) => store.state.reconstruction.localReconstructionList.filter((m) => m.name === name);
  const describe = (m) => {
    const q = store.state.mapping.localMappingMissions;
    const qi = q.findIndex((x) => x.mission && x.mission.missionId === m.missionId);
    const j = (m.mappingInfo && m.mappingInfo.buildJob3d) || {};
    return { missionId: m.missionId, uuid: m.uuid, name: m.name, missionDir: dirs.getCurrentMissionLocalDir(m),
      queuePosition: qi, reconstruction3d: { status: statusName(j.lastStatus), code: j.lastStatus, progress: j.progress } };
  };
  // Terra's default text notice has a promise-backed OK button. A form, a choice or a
  // custom callback can change the project, even when its button is also labelled OK.
  const noticeButton = (p) => {
    if (p.type || p.header?.text !== 'gs.prompt' || p.callback || typeof p.resolve !== 'function' || p.link || p.footer?.length !== 1) return null;
    const body = p.body;
    if (typeof body !== 'string' && !(typeof body?.content === 'string' && !body.checkbox && !body.list)) return null;
    const button = p.footer[0];
    return button && ['gs.sure', 'gs.ok'].includes(button.text) && [1, 2].includes(button.value) &&
      button.left_time == null && !button.hasClick ? button : null;
  };
  const goHome = async () => {
    const deadline = Date.now() + 20000;
    const acknowledged = new Set();
    let backRequested = false;
    try {
      while (Date.now() < deadline) {
        const { popConfigList, popWindowConfig } = store.state.prompt;
        const top = popConfigList[0]; // Terra mounts only the first item in this stack.
        if (popWindowConfig && popWindowConfig !== top) return false;
        if (top) {
          if (!acknowledged.has(top)) {
            const button = noticeButton(top);
            if (!button) return false;
            const tips = byMethod('onItemSwitch', (c) => c.props.config === top);
            if (tips) {
              acknowledged.add(top);
              tips.proxy.onItemSwitch(button.value);
            }
          }
        } else if (atHome()) {
          return true;
        } else if (!backRequested) {
          const back = byMethod('goBack', (c) => c.parent && c.parent.type.name === 'MainLayout');
          if (back) {
            backRequested = true;
            await back.proxy.goBack();
          }
        }
        await sleep(100);
      }
    } catch (_) { /* A failed navigation must preserve the original submission outcome. */ }
    return false;
  };
  return { store, dialogs, codes, sleep, byMethod, waitFor, pops, popText, curType, atHome, findMission, describe, goHome };
}

async function rendererStatus(P) {
  const T = terraRuntime(P);
  const found = T.findMission(P.name);
  return { ok: true, exists: found.length > 0, missions: found.map(T.describe), page: T.atHome() ? 'home' : T.curType(), popups: T.popText() };
}

async function rendererSubmit(P) {
  const T = terraRuntime(P);
  const { store } = T;
  // 0. preconditions, including a notice left by an earlier submission or application version
  const existing = T.findMission(P.name);
  if (existing.length) return Object.assign({ ok: true, state: 'exists' }, T.describe(existing[0]));
  if (!(await T.goHome())) {
    return { ok: false, stage: 'prepare', popups: T.popText(), error: T.pops().length ?
      'Terra 有待人工处理的弹窗，请处理后返回首页' : 'Terra 不在首页，且无法自动返回首页' };
  }
  let stage = 'create';
  let saved;
  let detail = {};
  const ident = () => T.describe(T.findMission(P.name)[0] || saved);
  try {
    // 1. create a visible-light mission (missionType 8) and confirm its name
    T.byMethod('chooseMissionType').proxy.chooseMissionType(8);
    const namePop = await T.waitFor(() => store.state.prompt.popConfigList[0], 15000);
    if (namePop?.header?.text !== 'gs.mission_name') throw new Error('未出现任务命名步骤');
    namePop.body.list[0].onchange(P.name);
    const draft = store.state.reconstruction.reconstruction;
    const acceptedName = draft?.name === P.name;
    namePop.callback(acceptedName ? 2 : 1);
    if (namePop.id || store.state.prompt.popConfigList[0] === namePop) store.commit('prompt/HIDE_POP_WINDOW', namePop.id);
    if (!acceptedName) throw new Error('Terra 不接受该任务名称');
    saved = await T.waitFor(() => { const mm = store.state.mapping.mappingMission; return mm && mm.missionId && mm.name === P.name ? mm : null; }, 30000);
    if (!saved) throw new Error('Terra 未保存新任务');
    const mid = saved.missionId;
    // 2. import the photo directory through Terra's own import path
    stage = 'import';
    const importer = await T.waitFor(() => T.byMethod('getImportImages'), 15000);
    if (!importer) throw new Error('未进入影像导入页面');
    const original = T.dialogs.getPathExtra;
    let asked = false;
    T.dialogs.getPathExtra = () => { asked = true; T.dialogs.getPathExtra = original; return Promise.resolve([P.photos]); };
    try { importer.proxy.openFileBrowser(2); } finally { await T.sleep(1000); T.dialogs.getPathExtra = original; }
    if (!asked) throw new Error('Terra 未请求照片目录');
    const m = store.state.mapping;
    const pageImages = () => { const c = T.byMethod('getImportImages'); return c && Array.isArray(c.proxy.curImageInfoList) ? c.proxy.curImageInfoList.length : 0; };
    const imported = await T.waitFor(() => {
      if (T.pops().length) return 'popup';
      const total = m.imageImportProgressMap[mid] && m.imageImportProgressMap[mid].totalCount;
      const busy = m.missionReadingExifMap[mid] || m.missionGettingImagePathList[mid];
      return !busy && total > 0 && pageImages() >= total ? 'done' : null;
    }, P.importTimeoutMs, 1000);
    if (imported !== 'done') {
      detail = { found: m.imageImportProgressMap[mid]?.totalCount || 0, imported: pageImages() };
      throw new Error(imported === 'popup' ? 'Terra 导入照片时弹出提示' : '照片导入超时');
    }
    // 3. confirm acceptance against Terra's local queue, even if a notification also appeared
    stage = 'start';
    detail = { images: pageImages() };
    const footer = T.byMethod('onClickStartMapping');
    if (!footer) throw new Error('未找到开始重建入口');
    await footer.proxy.onClickStartMapping();
    const queued = await T.waitFor(() => {
      if (m.localMappingMissions.some((x) => x.mission && x.mission.missionId === mid)) return 'queued';
      return T.pops().length ? 'popup' : null;
    }, 60000, 500);
    if (queued !== 'queued') throw new Error(queued === 'popup' ? 'Terra 开始重建时弹出提示' : 'Terra 未将任务加入建模队列');
    const home = await T.goHome();
    return { ok: true, state: 'queued', ...detail, home, ...ident() };
  } catch (err) {
    const failure = { ok: false, stage, error: String(err?.message || err), popups: T.popText(), ...detail };
    if (saved) Object.assign(failure, ident());
    failure.home = await T.goHome();
    return failure;
  }
}

async function main() {
  const args = parseArgs(process.argv.slice(2));
  const write = (obj) => { const s = JSON.stringify(obj); if (args.out) fs.writeFileSync(args.out, s, 'utf8'); else process.stdout.write(s + '\n'); };
  try {
    if (!args.name) throw new Error('缺少 --name');
    const pid = args.pid ? Number(args.pid) : terraMainPid();
    const t = await attach(pid);
    let result;
    try {
      if (args.cmd === 'status') {
        result = await t.renderer(rendererStatus.toString(), { name: args.name }, 60000);
        for (const m of result.missions || []) m.osgbMetadata = fs.existsSync(path.join(m.missionDir, 'models/pc/0/terra_osgbs/metadata.xml'));
      } else if (args.cmd === 'submit') {
        let dir = false;
        try { dir = path.isAbsolute(args.photos) && fs.statSync(args.photos).isDirectory(); } catch (_) { dir = false; }
        if (!dir) throw new Error('照片目录无效：' + args.photos);
        const importTimeoutMs = Number(args['import-timeout'] || 1800) * 1000;
        result = await t.renderer(rendererSubmit.toString(), { name: args.name, photos: path.normalize(args.photos), importTimeoutMs }, importTimeoutMs + 180000);
      } else throw new Error('未知命令 ' + args.cmd);
    } finally { await t.close(); }
    write(result);
  } catch (e) {
    write({ ok: false, stage: 'bridge', error: String((e && e.message) || e) });
  }
  process.exit(0);
}

if (require.main === module) main();
module.exports = { rendererSubmit, rendererStatus };
