'use strict';
const assert = require('node:assert/strict');
const test = require('node:test');
const { rendererSubmit, rendererStatus } = require('../internal/terra/bridge.js');

const gpsError = 'gs.reconstruction_known_coordinate_not_supported_when_no_gps';
const first = { name: 'DJI_0965.MP4_1156', photos: 'D:/1156', importTimeoutMs: 2000 };
const next = { name: '中铁瑞园别墅_2822', photos: 'D:/2822', importTimeoutMs: 2000 };

// The same simulated Terra window survives successive bridge invocations.
function workstation(t) {
  const prompt = { popConfigList: [], popWindowConfig: null };
  const reconstruction = { localReconstructionList: [] };
  const mapping = { mappingMission: null, localMappingMissions: [], imageImportProgressMap: {},
    missionReadingExifMap: {}, missionGettingImagePathList: {} };
  const store = { state: { prompt, reconstruction, mapping }, commit(mutation) {
    assert.equal(mutation, 'prompt/HIDE_POP_WINDOW');
    prompt.popConfigList.shift();
  } };
  const screen = { page: 0, clicks: [], back: 0, images: [], afterStart: null, afterImport: null };
  const dialogs = { getPathExtra() { throw Error('unexpected folder chooser'); }, saveAs() {} };
  const modules = { c: { app: { exports: { dialogs, dirs: { getCurrentMissionLocalDir: m => m.name },
    constants: { mappingStatusCode: { running: 1001 }, missionNameReg: /.+/ } } } } };
  function notice(body, options = {}) {
    const config = { header: { text: 'gs.prompt' }, body, footer: [{ text: 'gs.sure', value: 1 }],
      resolve: answer => screen.clicks.push(answer.value), ...options };
    prompt.popConfigList.unshift(config);
    return config;
  }
  function chooseMissionType(type) {
    assert.equal(type, 8);
    assert.equal(screen.page, 0);
    assert.equal(prompt.popConfigList.length, 0);
    const mission = { name: '' };
    reconstruction.reconstruction = mission;
    notice({ list: [{ onchange: name => { mission.name = name; } }] }, {
      type: 1, header: { text: 'gs.mission_name' }, callback(value) {
        assert.equal(value, 2);
        mission.missionId = 8137 + reconstruction.localReconstructionList.length;
        reconstruction.localReconstructionList.push(mission);
        mapping.mappingMission = mission;
        screen.page = 5;
        screen.images = [];
      },
    });
  }
  function openFileBrowser() {
    dialogs.getPathExtra();
    screen.images = ['one.jpg', 'two.jpg'];
    mapping.imageImportProgressMap[mapping.mappingMission.missionId] = { totalCount: screen.images.length };
    if (screen.afterImport) screen.afterImport();
  }
  function start() {
    if (screen.afterStart) return screen.afterStart();
    mapping.localMappingMissions.push({ mission: mapping.mappingMission });
    mapping.mappingMission.mappingInfo = { buildJob3d: { lastStatus: 1001 } };
  }
  function goBack() {
    screen.back++;
    assert.equal(prompt.popConfigList.length, 0);
    screen.page = 0;
    if (screen.afterBack) screen.afterBack();
  }
  let uid = 0;
  function component(methods, props = {}, data = {}, parent = null) {
    return { component: { uid: ++uid, type: { methods }, props, data, parent, proxy: { ...methods, ...props } } };
  }
  const tree = { get children() {
    const views = [component({ upMissionTypeChange() {} }, {}, { curMissionType: screen.page })];
    if (screen.page === 0) views.push(component({ chooseMissionType }));
    else views.push(component({ getImportImages() {}, openFileBrowser }, { curImageInfoList: screen.images }),
      component({ onClickStartMapping: start }), component({ goBack }, {}, {}, { type: { name: 'MainLayout' } }));
    const config = prompt.popConfigList[0];
    if (config && !config.type) views.push(component({ onItemSwitch(value) {
      assert.equal(config, prompt.popConfigList.shift());
      config.resolve({ value, checked: true });
    } }, { config }));
    return views;
  } };
  const app = { config: { globalProperties: { $store: store } }, _container: { _vnode: tree } };
  global.document = { querySelector: () => ({ __vue_app__: app }) };
  global.window = { webpackChunkpc_gs_pro_fe: { push: chunk => chunk[2](modules) } };
  t.after(() => { delete global.document; delete global.window; });
  return { screen, prompt, notice, mapping };
}

test('a rejected video submission keeps its error and mission, then the next photo task queues', async t => {
  const { screen, prompt, notice } = workstation(t);
  screen.afterStart = () => notice({ content: gpsError }); // Terra normalizes the string body on mount.
  const failed = await rendererSubmit(first);
  assert.equal(failed.stage, 'start');
  assert.equal(failed.missionId, 8137);
  assert.deepEqual(failed.popups, ['gs.prompt：' + gpsError]);
  assert.equal(failed.home, true);
  assert.deepEqual(screen.clicks, [1]);
  assert.equal(screen.page, 0);
  assert.equal(prompt.popConfigList.length, 0);
  screen.afterStart = null;
  const accepted = await rendererSubmit(next);
  assert.equal(accepted.state, 'queued');
  assert.equal(accepted.missionId, 8138);
  assert.equal(accepted.home, true);
  assert.equal((await rendererSubmit(next)).missionId, 8138);
  assert.equal(screen.back, 2);
});

for (const page of [0, 5]) {
  test(`a stale notice on page ${page} survives status lookup and clears before creation`, async t => {
    const { screen, notice } = workstation(t);
    screen.page = page;
    notice(gpsError);
    assert.equal((await rendererStatus(next)).popups.length, 1);
    assert.deepEqual(screen.clicks, []);
    assert.equal((await rendererSubmit(next)).state, 'queued');
    assert.deepEqual(screen.clicks, [1]);
  });
}

test('an unfamiliar import notice is recorded before its acknowledgement', async t => {
  const { screen, notice } = workstation(t);
  screen.afterImport = () => notice('gs.new_import_error');
  const failed = await rendererSubmit(first);
  assert.equal(failed.stage, 'import');
  assert.deepEqual(failed.popups, ['gs.prompt：gs.new_import_error']);
  assert.equal(failed.home, true);
  assert.deepEqual(screen.clicks, [1]);
});

test('choices, custom actions and forms stay pending even when the home page is underneath', async t => {
  const { screen, notice, prompt } = workstation(t);
  for (const options of [
    { footer: [{ text: 'gs.cancel', value: 0 }, { text: 'gs.sure', value: 1 }] },
    { callback() { throw Error('must not run'); } },
    { body: { content: 'terms', checkbox: [{ text: 'agree' }] } },
    { type: 1 }, { footer: [{ text: 'gs.delete', value: 1 }] },
  ]) {
    const pending = notice('gs.prompt', options);
    assert.equal((await rendererSubmit(next)).stage, 'prepare');
    assert.equal(prompt.popConfigList[0], pending);
    prompt.popConfigList.shift();
  }
  assert.deepEqual(screen.clicks, []);
  assert.equal(screen.back, 0);
});

test('a notice raised by back navigation clears before the home page is reported ready', async t => {
  const { screen, notice, prompt } = workstation(t);
  screen.afterBack = () => notice('gs.editor_closed');
  assert.equal((await rendererSubmit(first)).home, true);
  assert.deepEqual(screen.clicks, [1]);
  assert.equal(prompt.popConfigList.length, 0);
});

test('an exception while acknowledging keeps the submission stage, error and mission ID', async t => {
  const { screen, notice } = workstation(t);
  screen.afterStart = () => {
    notice(gpsError, { resolve() { throw Error('acknowledgement failed'); } });
    throw Error('reconstruction failed');
  };
  const failed = await rendererSubmit(first);
  assert.equal(failed.stage, 'start');
  assert.equal(failed.error, 'reconstruction failed');
  assert.deepEqual(failed.popups, ['gs.prompt：' + gpsError]);
  assert.equal(failed.missionId, 8137);
  assert.equal(failed.home, false);
});

test('a blocked recovery preserves the original failure, and an accepted queue entry stays accepted', async t => {
  const { screen, prompt, notice, mapping } = workstation(t);
  const decision = () => notice('gs.choice', { footer: [{ text: 'gs.cancel', value: 0 }, { text: 'gs.sure', value: 1 }] });
  screen.afterStart = decision;
  const failed = await rendererSubmit(first);
  assert.equal(failed.stage, 'start');
  assert.equal(failed.home, false);
  assert.equal(failed.missionId, 8137);
  assert.equal((await rendererSubmit(next)).stage, 'prepare');
  prompt.popConfigList.shift(); // operator resolves the decision
  screen.afterStart = () => { mapping.localMappingMissions.push({ mission: mapping.mappingMission }); decision(); };
  const accepted = await rendererSubmit(next);
  assert.equal(accepted.state, 'queued');
  assert.equal(accepted.home, false);
  assert.equal(prompt.popConfigList.length, 1);
  assert.deepEqual(screen.clicks, []);
});
