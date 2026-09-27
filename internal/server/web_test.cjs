// Run with: node --test internal/server/web_test.cjs (no packages required).
const { test } = require('node:test');
const assert = require('node:assert/strict');
const { readFileSync } = require('node:fs');
const vm = require('node:vm');

const source = readFileSync(`${__dirname}/web/app.js`, 'utf8');
function viewer() {
  const elements = new Map();
  const document = {
    createElement: () => ({ getContext: () => ({}) }),
    querySelector: (key) => {
      if (!elements.has(key)) elements.set(key, { hidden: true, dataset: {}, classList: { toggle() {} } });
      return elements.get(key);
    },
  };
  const ctx = vm.createContext({ document, window: {}, Date, setTimeout() {}, console });
  vm.runInContext(source.slice(0, source.lastIndexOf('\nsetupTop();')), ctx);
  vm.runInContext(`
    state.model = {
      generatedAt: '2026-09-26T12:00:00Z', system: { name: 'demo' },
      containers: [{ id: 'app', name: 'Application', path: '', components: [
        { id: 'server', name: 'internal/server', path: 'internal/server', files: [
          { path: 'internal/server/server.go' }, { path: 'internal/server/server_test.go' }
        ] },
        { id: 'client', name: 'client', path: 'client', files: [{ path: 'client/main.ts' }] }
      ] }],
      externals: [{ id: 'db', name: 'PostgreSQL' }],
      git: { since: '2026-06-28T00:00:00Z', commits: [
        { hash: 'worktree', worktree: true, time: '2026-09-26T12:00:00Z', changes: [{ path: 'client/main.ts', component: 'client', added: 3, deleted: 1 }] },
        { hash: 'recent', time: '2026-09-26T09:00:00Z', changes: [{ path: 'internal/server/server.go', component: 'server', added: 12, deleted: 2 }] },
        { hash: 'old', time: '2026-08-01T09:00:00Z', changes: [{ path: 'internal/server/server.go', component: 'server', added: 100, deleted: 0 }] }
      ] }
    };
    window.CARTA_MODEL = state.model;
    state.idx = buildIndex(state.model);
    state.win = '7d';
    state.act = computeActivity();
  `, ctx);
  return { run: (code) => vm.runInContext(code, ctx), ctx, elements };
}

test('search finds components, file paths, and external systems without case sensitivity', () => {
  const { run } = viewer();
  assert.equal(run(`searchElements('SERVER')[0].key`), 'server');
  assert.equal(run(`searchElements('server.go')[0].key`), 'file:internal/server/server.go');
  assert.equal(run(`searchElements('POSTGRES')[0].key`), 'db');
  assert.equal(run(`searchElements('missing').length`), 0);
  assert.equal(run(`searchElements('   ').some(r => r.type === 'file')`), false);
});

test('daily chart uses the selected activity period and agrees with totals', () => {
  const { run } = viewer();
  assert.ok(run('dailySeries().length') <= 8);
  assert.equal(run('dailySeries().reduce((sum, day) => sum + day.added, 0)'), 15);
  assert.equal(run('dailySeries().reduce((sum, day) => sum + day.deleted, 0)'), 3);
});

test('uncommitted chart excludes committed changes from the same day', () => {
  const { run } = viewer();
  run(`state.win = 'now'; state.act = computeActivity();`);
  assert.equal(run('dailySeries().length'), 1);
  assert.equal(run('dailySeries()[0].added'), 3);
  assert.equal(run('dailySeries()[0].deleted'), 1);
  assert.equal(run('dailySeries()[0].commits'), 0);
});

test('failed refresh is shown as offline while retaining the previous model', async () => {
  const { run, ctx, elements } = viewer();
  ctx.fetch = async () => ({ status: 500 });
  await run('poll()');
  assert.equal(elements.get('#live').textContent, 'Offline');
  assert.equal(elements.get('#live').hidden, false);
  assert.equal(run('state.model.system.name'), 'demo');
});

test('a not-modified response keeps the viewer live', async () => {
  const { run, ctx, elements } = viewer();
  ctx.fetch = async () => ({ status: 304 });
  await run('poll()');
  assert.equal(elements.get('#live').textContent, 'Live');
});

test('fit keeps a tall architecture inside the canvas', () => {
  const { run } = viewer();
  run(`
    $('#canvas').clientWidth = 800;
    $('#canvas').clientHeight = 480;
    $('#map .viewport').setAttribute = () => {};
    state.size = { width: 500, height: 900, top: -46 };
    fit();
  `);
  assert.ok(run('state.view.y + state.size.top * state.view.k') >= 0);
  assert.ok(run('state.view.y + state.size.height * state.view.k') <= 480);
});

test('architecture chooses the more readable layout for wide and narrow screens', () => {
  const { run } = viewer();
  run(`
    var nodes = Array.from({ length: 5 }, (_, i) => ({ key: String(i), w: 228, h: 100 }));
    var edges = nodes.slice(1).map((n, i) => ({ from: String(i), to: n.key, weight: 1 }));
  `);
  assert.equal(run('graphLayout(nodes, edges, 1000, 480).horizontal'), true);
  assert.equal(run('graphLayout(nodes, edges, 340, 430).horizontal'), false);
  assert.equal(run('graphLayout(nodes, edges, 1000, 480).pos.get("0").w'), 228);
  assert.ok(run('graphLayout(nodes, edges, 1000, 480).pos.get("1").x > graphLayout(nodes, edges, 1000, 480).pos.get("0").x + 228'));
});
