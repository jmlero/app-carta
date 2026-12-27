// Run with: node --test internal/server/web_test.cjs (no packages required).
const { test } = require('node:test');
const assert = require('node:assert/strict');
const { readFileSync } = require('node:fs');
const vm = require('node:vm');

const source = readFileSync(`${__dirname}/web/app.js`, 'utf8');
function viewer(url = 'http://localhost/?theme=light') {
  const elements = new Map();
  const document = {
    createElement: () => ({ getContext: () => ({}) }),
    querySelector: (key) => {
      if (!elements.has(key)) elements.set(key, { hidden: true, dataset: {}, close() { this.open = false; }, classList: { toggle() {}, add() {}, remove() {}, contains() { return false; } } });
      return elements.get(key);
    },
    querySelectorAll: () => [],
  };
  const location = new URL(url);
  const history = {
    pushState(_, __, next) { location.href = new URL(next, location).href; },
    replaceState(_, __, next) { location.href = new URL(next, location).href; },
  };
  const ctx = vm.createContext({ document, window: {}, Date, URL, URLSearchParams, location, history, AbortController, setTimeout() {}, clearTimeout() {}, console });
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

test('a quiet Git project renders zero activity even with an older null commit list', () => {
  const { run } = viewer();
  run('state.model.git.commits = null; state.act = computeActivity();');
  assert.equal(run('state.act.commits.length'), 0);
  assert.equal(run('dailySeries().every(d => d.added === 0 && d.deleted === 0)'), true);
});

test('a short history scan only offers periods covered by the model', () => {
  const { run, ctx } = viewer();
  const periods = ['now', '1d', '7d', '30d', '90d'].map(w => ({ dataset: { w } }));
  ctx.document.querySelectorAll = selector => selector === '#window button' ? periods : [];
  run(`
    render = () => {};
    state.model.git.since = '2026-09-25T12:00:00Z';
    setModel(state.model);
  `);
  assert.equal(run('state.win'), '1d');
  assert.deepEqual(periods.filter(b => !b.hidden).map(b => b.dataset.w), ['now', '1d']);
  run(`state.model.git.since = state.model.generatedAt; setModel(state.model);`);
  assert.equal(run('state.win'), 'now');
});

test('a directory without Git shows source metrics and hides activity controls', () => {
  const { run } = viewer();
  run(`
    delete state.model.git;
    state.model.totals = { files: 3, loc: 100, testLoc: 25, languages: { go: 70, typescript: 30 } };
    state.model.relations = [];
    state.act = computeActivity();
    renderTiles(); renderComparison(); renderLegend();
  `);
  assert.match(run(`$('#tiles').innerHTML`), /Go.*TypeScript/);
  assert.match(run(`$('#tiles').innerHTML`), /Test code.*25%/);
  assert.doesNotMatch(run(`$('#tiles').innerHTML`), /Commits|Agent contribution/);
  assert.doesNotMatch(run(`$('#legend').innerHTML`), /Uncommitted|Lines added/);
  assert.equal(run(`$('.period').hidden && $('.panel-tabs').hidden && $('.chart-card').hidden`), true);
});

test('commit rows count only files in the selection and opening the commit keeps the full change', () => {
  const { run } = viewer();
  run(`
    state.model.git.commits[1].changes.push({ path: 'client/main.ts', component: 'client', added: 50, deleted: 18 });
    state.act = computeActivity();
    state.panelTab = 'activity';
  `);
  const panel = run(`panelElement('file:internal/server/server.go', false)`);
  assert.match(panel, /data-commit="recent".*\+12<.*−2<.*1 file</);
  assert.doesNotMatch(panel, /data-commit="worktree"/);
  assert.match(run(`state.focus = 'recent'; panelCommit()`), /\+62<.*−20<.*2 files across 2 components/);
});

test('changed files combine commits and local edits, rank by lines touched and filter within the scope', () => {
  const { run } = viewer();
  run(`
    state.model.git.commits[1].changes.push(
      { path: 'client/main.ts', component: 'client', added: 2, deleted: 1 },
      { path: 'gone.py', added: 0, deleted: 22 }
    );
    state.act = computeActivity();
  `);
  assert.equal(run(`changedFiles('system').map(f => f.path).join(',')`), 'gone.py,internal/server/server.go,client/main.ts');
  assert.equal(run(`changedFiles('app', 'CLIENT/')[0].added`), 5);
  assert.equal(run(`changedFiles('client')[0].deleted`), 2);
  assert.equal(run(`changedFiles('server', 'client').length`), 0);
  assert.equal(run(`deltaOf('system').changedFiles`), 3);
  assert.equal(run(`deltaOf('app').changedFiles`), 2);
  assert.equal(run(`deltaOf('client').changedFiles`), 1);
  run(`state.win = 'now'; state.act = computeActivity();`);
  assert.equal(run(`changedFiles('system').length`), 1);
  assert.equal(run(`changedFiles('system')[0].added`), 3);
});

test('changed paths link to current files, escape names, and keep missing paths readable', () => {
  const { run } = viewer();
  run(`
    state.model.git.commits[0].changes.push({ path: '<gone>.ts', added: 0, deleted: 20 });
    state.act = computeActivity();
    state.focus = 'worktree';
  `);
  for (const html of [run(`fileRows(changedFiles('system'))`), run('panelCommit()')]) {
    assert.match(html, /data-select="file:client\/main.ts"/);
    assert.match(html, /&lt;gone&gt;.ts/);
    assert.doesNotMatch(html, /<gone>|data-select="file:&lt;gone/);
    assert.match(html, /Off map/);
  }
});

test('changed files highlight the filtered paths and their owners, including results beyond the first page', () => {
  const { run } = viewer();
  run(`
    for (let i = 0; i < 35; i++) state.model.git.commits[1].changes.push({
      path: 'internal/server/test' + i + '.go', component: 'server', added: 10, deleted: 0
    });
    state.act = computeActivity();
    state.level = 'container'; state.scope = 'app'; state.panelTab = 'files';
    state.fileQuery = 'server';
  `);
  assert.match(run('fileResults()'), /6 remaining/);
  assert.equal(run(`state.reviewKeys.has('file:internal/server/test9.go')`), true);
  assert.equal(run(`state.reviewKeys.has('app') && state.reviewKeys.has('server')`), true);
  assert.equal(run(`state.reviewKeys.has('client')`), false);
  assert.doesNotMatch(run('state.fileLimit = 60; fileResults()'), /remaining/);
  assert.match(run(`state.selected = 'client'; fileResults()`), /No matching files/);
  assert.match(run(`state.fileQuery = ''; fileResults()`), /main.ts/);
});

test('reviewing files keeps the links between matching nodes legible', () => {
  const { run } = viewer();
  run(`
    const edge = { dataset: { from: 'client', to: 'server' }, classList: {
      toggle(name, on) { this[name] = on; }
    } };
    $('#map .view').querySelectorAll = s => s === '.edge' ? [edge] : [];
    state.panelTab = 'files'; fileResults(); syncMap();
  `);
  assert.equal(run(`edge.classList['review-link']`), true);
  assert.equal(run(`state.fileQuery = 'client'; fileResults(); syncMap(); edge.classList['review-link']`), false);
});

test('opening a large commit renders file details in pages and counts all lines', () => {
  const { run } = viewer();
  run(`
    state.model.git.commits[1].changes = Array.from({length: 80}, (_, i) => ({
      path: 'src/' + i + '.go', component: 'server', added: 2, deleted: 1
    }));
    state.act = computeActivity(); state.focus = 'recent';
  `);
  const first = run('panelCommit()');
  assert.match(first, /\+160<.*−80<.*80 files across 1 component/);
  assert.equal((first.match(/Off map/g) || []).length, 30);
  assert.match(first, /50 remaining/);
  assert.match(run('state.fileLimit = 60; fileResults()'), /20 remaining/);
});

test('the files tab follows the selected component and displays its count and period', () => {
  const { run } = viewer();
  run(`
    $('#panel').setAttribute = () => {};
    state.selected = 'server'; state.panelTab = 'files';
    renderPanel();
  `);
  assert.equal(run(`$('#file-total').textContent`), '1');
  const panel = run(`$('#panel').innerHTML`);
  assert.match(panel, /internal\/server/);
  assert.match(panel, /last 7 days/);
  assert.match(panel, /data-select="file:internal\/server\/server.go"/);
  assert.doesNotMatch(panel, /client\/main.ts/);
  run(`state.win = 'now'; state.act = computeActivity(); renderPanel()`);
  assert.equal(run(`$('#file-total').textContent`), '0');
  assert.match(run(`$('#panel').innerHTML`), /No uncommitted source changes/);
});

test('a live refresh keeps the active path filter and caret even as results disappear', () => {
  const { run, ctx, elements } = viewer();
  run(`
    $('#panel').setAttribute = () => {};
    state.panelTab = 'files'; state.fileQuery = 'server';
    state.selected = 'server'; state.win = 'now'; state.act = computeActivity();
    $('#file-filter').focus = function () { this.focused = true; };
    $('#file-filter').setSelectionRange = function (a, b) { this.range = a + '-' + b; };
  `);
  ctx.document.activeElement = { id: 'file-filter', selectionStart: 2, selectionEnd: 4 };
  run('renderPanel()');
  assert.match(elements.get('#panel').innerHTML, /value="server"/);
  assert.equal(elements.get('#file-filter').focused, true);
  assert.equal(elements.get('#file-filter').range, '2-4');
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

test('a live window expires commits even when the server reports no file changes', async () => {
  const { run, ctx } = viewer();
  ctx.fetch = async () => ({ status: 304 });
  run(`
    delete window.CARTA_MODEL;
    state.focus = 'recent';
    const clock = Date.parse('2026-10-03T09:00:01Z');
    Date = class extends Date { static now() { return clock; } };
    renderTop = renderComparison = renderTiles = renderChart = renderCrumbs = renderMap = renderPanel = () => {};
  `);
  await run('poll()');
  assert.equal(run('state.act.total.commits'), 0);
  assert.equal(run('state.act.total.added'), 3);
  assert.equal(run('state.focus'), null);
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

test('laptop zoom keeps a readable name and change counts before switching to names alone', () => {
  const { run } = viewer();
  run(`
    $('#map .viewport').setAttribute = () => {};
    const classes = new Set();
    $('#map').classList.toggle = (name, on) => on ? classes.add(name) : classes.delete(name);
    state.view.k = 0.62; applyView();
  `);
  assert.equal(run(`classes.has('compact') && !classes.has('far')`), true);
  assert.equal(run(`state.view.k = 0.4; applyView(); classes.has('far') && !classes.has('compact')`), true);
  assert.equal(run(`state.view.k = 1; applyView(); classes.size`), 0);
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

function comparisonFixture(run) {
  run(`
    var stats = (files, loc, testLoc = 0) => ({ files, loc, testLoc, languages: { typescript: loc } });
    var component = (id, path, files) => ({ id, path, name: path, stats: stats(files.length, files.reduce((n, f) => n + f.loc, 0)), files });
    var before = {
      system: { name: 'demo' }, totals: stats(3, 30, 10),
      containers: [{ id: 'old-name', name: 'Old name', path: '', stats: stats(3, 30, 10), dependencies: ['pg'], components: [
        component('old-name:src', 'src', [{ path: 'src/main.ts', loc: 10 }]),
        component('old-name:legacy', 'src/legacy', [{ path: 'src/legacy/job.ts', loc: 10 }, { path: 'src/legacy/job.test.ts', loc: 10, test: true }])
      ] }], externals: [], relations: [{ from: 'old-name:src', to: 'old-name:legacy', weight: 1 }]
    };
    var after = {
      system: { name: 'demo' }, totals: stats(2, 25),
      containers: [{ id: 'new-name', name: 'New name', path: '', stats: stats(2, 25), dependencies: ['redis'], components: [
        component('new-name:src', 'src', [{ path: 'src/main.ts', loc: 10 }]),
        component('new-name:jobs', 'src/jobs', [{ path: 'src/jobs/job.ts', loc: 15 }])
      ] }], externals: [], relations: [{ from: 'new-name:src', to: 'new-name:jobs', weight: 1 }]
    };
    var comparison = {
      from: { revision: { hash: 'aaaaaaa', ref: 'v1', subject: 'First', time: '2026-01-01T00:00:00Z' }, model: before },
      to: { revision: { hash: 'bbbbbbb', ref: 'main', subject: 'Second', time: '2026-02-01T00:00:00Z' }, model: after },
      files: [
        { path: 'src/main.ts', status: 'modified' },
        { path: 'src/legacy/job.ts', status: 'removed' },
        { path: 'src/legacy/job.test.ts', status: 'removed' },
        { path: 'src/jobs/job.ts', status: 'added' }
      ]
    };
  `);
}

test('version comparison matches architecture by path even when package names change', () => {
  const { run } = viewer();
  comparisonFixture(run);
  run('var diff = compareVersions(comparison);');
  assert.equal(run('diff.containers.filter(r => r.status === "added" || r.status === "removed").length'), 0);
  assert.equal(run('diff.components.filter(r => r.status === "added")[0].name'), 'src/jobs');
  assert.equal(run('diff.components.filter(r => r.status === "removed")[0].name'), 'src/legacy');
  assert.equal(run('diff.dependencies.filter(r => r.status === "added").length'), 1);
  assert.equal(run('diff.dependencies.filter(r => r.status === "removed").length'), 1);
  assert.equal(run('diff.libraries.filter(r => r.status === "added")[0].name'), 'redis');
});

test('version comparison shows net metrics and content changes with unchanged LOC', () => {
  const { run } = viewer();
  comparisonFixture(run);
  run('var diff = compareVersions(comparison);');
  assert.equal(run('diff.metrics.find(r => r.label === "Lines of code").after - diff.metrics.find(r => r.label === "Lines of code").before'), -5);
  assert.equal(run('diff.metrics.find(r => r.label === "Test code (LOC)").after'), 0);
  assert.equal(run('diff.files.find(r => r.name === "src/main.ts").status'), 'modified');
  assert.equal(run('diff.files.find(r => r.name === "src/main.ts").after'), 10);
  assert.equal(run('diff.files.find(r => r.name === "src/main.ts").before'), 10);
  assert.equal(run('compareVersions({ from: comparison.from, to: comparison.from, files: [] }).components.length'), 0);
});

test('live refresh retains the selected Git snapshot', async () => {
  const { run, ctx } = viewer();
  comparisonFixture(run);
  run(`state.comparison = comparison; state.comparisonSide = 'to'; state.model = after; state.idx = buildIndex(after);`);
  ctx.fetch = async () => ({ status: 200, json: async () => ({ system: { name: 'Updated live project' }, git: {} }), headers: { get: () => 'new-etag' } });
  await run('poll()');
  assert.equal(run('state.model.system.name'), 'demo');
  assert.equal(run('state.liveModel.system.name'), 'Updated live project');
  assert.equal(run('state.etag'), 'new-etag');
});

test('comparison errors preserve the previous result and display a useful message', async () => {
  const { run, ctx, elements } = viewer();
  comparisonFixture(run);
  run(`state.comparison = comparison; $('#compare-from').value = 'v1'; $('#compare-to').value = 'missing';`);
  ctx.fetch = async () => ({ ok: false, text: async () => 'Choose an existing local commit, tag, or branch.' });
  await run('loadComparison()');
  assert.equal(run('state.comparison.to.revision.ref'), 'main');
  assert.match(elements.get('#compare-status').textContent, /existing local commit/);
  assert.equal(elements.get('#compare-submit').disabled, false);
});

test('comparison maps keep unchanged dependencies across renamed container IDs', () => {
  const { run } = viewer();
  comparisonFixture(run);
  run(`
    after.containers[0].components[1].path = 'src/legacy';
    state.comparison = comparison; state.comparisonDiff = compareVersions(comparison);
    state.comparisonSide = 'to'; state.model = after; state.idx = buildIndex(after);
    state.act = computeActivity(); state.level = 'container'; state.scope = 'new-name';
  `);
  assert.equal(run('buildGraph().edges[0].isNew'), false);
  run(`after.containers[0].components[1].path = 'src/jobs'; state.comparisonDiff = compareVersions(comparison);`);
  assert.equal(run('buildGraph().edges[0].isNew'), true);
  run(`state.comparisonSide = 'from'; state.model = before; state.idx = buildIndex(before); state.act = computeActivity(); state.scope = 'old-name';`);
  assert.equal(run('buildGraph().edges[0].isRemoved'), true);
  assert.equal(run('versionChange("old-name:legacy")'), 'removed');
});

test('large file change lists can be expanded without dropping changes', () => {
  const { run } = viewer();
  comparisonFixture(run);
  run(`comparison.files = Array.from({ length: 75 }, (_, i) => ({ path: 'file' + i + '.ts', status: 'added' })); state.comparisonDiff = compareVersions(comparison);`);
  assert.equal(run('(comparisonRows("files").match(/data-compare-key=/g) || []).length'), 50);
  assert.match(run('comparisonRows("files")'), /25 remaining/);
  run('state.comparisonLimits.files = 100;');
  assert.equal(run('(comparisonRows("files").match(/data-compare-key=/g) || []).length'), 75);
});

test('returning to the live project cancels a loading comparison and ignores its late response', async () => {
  const { run, ctx } = viewer();
  comparisonFixture(run);
  run(`state.liveModel = state.model; setModel = (m) => { state.model = m; }; $('#compare-from').value = 'v1'; $('#compare-to').value = 'main';`);
  let resolve;
  ctx.fetch = (_, options) => new Promise((done) => { resolve = () => done({ ok: true, json: async () => run('comparison') }); ctx.signal = options.signal; });
  const loading = run('loadComparison()');
  run('returnToLive()');
  assert.equal(ctx.signal.aborted, true);
  resolve(); await loading;
  assert.equal(run('state.comparisonSide'), null);
  assert.equal(run('state.comparison'), null);
  assert.equal(run('state.model === state.liveModel'), true);
});

test('model, history, and comparison requests all use the active project', async () => {
  const { run, ctx } = viewer();
  run(`
    delete window.CARTA_MODEL;
    state.projectMode = true; state.project = 'project with spaces';
    setModel = (m) => { state.model = m; };
    $('#compare-from').value = 'v1'; $('#compare-to').value = 'main';
  `);
  const requests = [];
  ctx.fetch = async (url) => {
    const parsed = new URL(url, ctx.location);
    requests.push(parsed);
    if (parsed.pathname === '/api/model') return { status: 304 };
    if (parsed.pathname === '/api/versions') return { ok: true, json: async () => ({ refs: [], commits: [] }) };
    return { ok: false, text: async () => 'Choose an existing local commit, tag, or branch.' };
  };
  await run('poll()');
  await run('loadVersions()');
  await run('loadComparison()');
  assert.deepEqual(requests.map((url) => url.pathname), ['/api/model', '/api/versions', '/api/compare']);
  assert.ok(requests.every((url) => url.searchParams.get('project') === 'project with spaces'));
  assert.equal(requests[2].searchParams.get('from'), 'v1');
  assert.equal(requests[2].searchParams.get('to'), 'main');
});

test('switching projects clears comparison, selection, search, and cached model state', () => {
  const { run, ctx, elements } = viewer('http://localhost/?theme=dark&project=alpha#/server');
  comparisonFixture(run);
  ctx.fetch = () => new Promise(() => {});
  run(`
    delete window.CARTA_MODEL;
    state.projectMode = true; state.project = 'alpha'; state.projects = [{ id: 'alpha', name: 'Alpha' }, { id: 'beta', name: 'Beta' }];
    state.comparison = comparison; state.comparisonSide = 'to'; state.comparisonDiff = compareVersions(comparison);
    state.comparisonRequest = new AbortController(); state.versionsRequest = new AbortController(); state.modelRequest = new AbortController();
    var oldRequests = [state.comparisonRequest, state.versionsRequest, state.modelRequest];
    state.comparisonLoading = true; state.comparisonLimits = { files: 100 }; state.liveModel = state.model;
    state.selected = 'server'; state.focus = 'recent'; state.scope = 'server'; state.level = 'component'; state.etag = 'old-etag';
    $('#search-dialog').open = true; $('#search-input').value = 'server'; $('#search-results').innerHTML = 'Old results';
    $('#compare-from').value = 'v1'; $('#compare-to').value = 'main'; $('#compare-results').innerHTML = 'Old comparison';
    switchProject('beta');
  `);
  assert.equal(run('state.project'), 'beta');
  assert.equal(run('oldRequests.every((request) => request.signal.aborted)'), true);
  for (const key of ['comparison', 'comparisonSide', 'comparisonDiff', 'liveModel', 'model', 'idx', 'selected', 'focus', 'scope', 'etag']) assert.equal(run(`state.${key}`), null, key);
  assert.equal(run('state.comparisonLoading'), false);
  assert.equal(run('state.level'), 'system');
  assert.equal(elements.get('#search-dialog').open, false);
  assert.equal(elements.get('#search-input').value, '');
  assert.equal(elements.get('#search-results').innerHTML, '');
  assert.equal(elements.get('#compare-results').innerHTML, '');
  assert.equal(elements.get('#compare-from').value, '');
  assert.equal(elements.get('#compare-to').value, 'HEAD');
  assert.equal(ctx.location.searchParams.get('theme'), 'dark');
  assert.equal(ctx.location.searchParams.get('project'), 'beta');
  assert.equal(ctx.location.hash, '');
});

test('late model, history, and comparison responses cannot replace the newly selected project', async () => {
  const { run, ctx, elements } = viewer('http://localhost/?project=alpha');
  comparisonFixture(run);
  run(`
    delete window.CARTA_MODEL;
    state.projectMode = true; state.project = 'alpha'; state.projects = [{ id: 'alpha', name: 'Alpha' }, { id: 'beta', name: 'Beta' }];
    setModel = (m) => { state.model = m; };
    $('#compare-from').value = 'v1'; $('#compare-to').value = 'main';
  `);
  const pending = [];
  ctx.fetch = (url, options) => new Promise((resolve) => pending.push({ url: new URL(url, ctx.location), options, resolve }));
  const model = run('poll()'), versions = run('loadVersions()'), comparison = run('loadComparison()');
  const switched = run(`switchProject('beta')`);
  assert.equal(pending.length, 4);
  assert.ok(pending.slice(0, 3).every((request) => request.options.signal.aborted));
  pending[3].resolve({ status: 200, json: async () => ({ system: { name: 'Beta' } }), headers: { get: () => 'beta-etag' } });
  await switched;
  pending[0].resolve({ status: 200, json: async () => ({ system: { name: 'Alpha' } }), headers: { get: () => 'alpha-etag' } });
  pending[1].resolve({ ok: true, json: async () => ({ refs: [{ ref: 'refs/heads/old', hash: '1234567' }], commits: [] }) });
  pending[2].resolve({ ok: true, json: async () => run('comparison') });
  await Promise.all([model, versions, comparison]);
  assert.equal(run('state.model.system.name'), 'Beta');
  assert.equal(run('state.liveModel.system.name'), 'Beta');
  assert.equal(run('state.etag'), 'beta-etag');
  assert.equal(run('state.comparison'), null);
  assert.equal(elements.get('#git-versions').innerHTML, '');
  assert.doesNotMatch(elements.get('#compare-status').textContent, /Comparison loaded/);
});

test('standalone snapshots do not fetch or show a project picker', async () => {
  const { run, ctx, elements } = viewer();
  let fetches = 0;
  ctx.fetch = async () => { fetches++; throw new Error('Snapshot requested network'); };
  await run('loadProjects()');
  assert.equal(fetches, 0);
  assert.equal(elements.get('#project-picker').hidden, true);
  assert.equal(run('state.model.system.name'), 'demo');
});

test('single-project serving keeps existing unscoped API requests and hides the picker', async () => {
  const { run, ctx, elements } = viewer();
  run('delete window.CARTA_MODEL;');
  const requests = [];
  ctx.fetch = async (url) => {
    requests.push(url);
    return url === 'api/projects' ? { ok: true, json: async () => ({ projects: [], multiProject: false }) } : { status: 304 };
  };
  await run('loadProjects()');
  assert.deepEqual(requests, ['api/projects', 'api/model']);
  assert.equal(elements.get('#project-picker').hidden, true);
});

test('an invalid project URL shows a useful status and lets the user choose a valid project', async () => {
  const { run, ctx, elements } = viewer('http://localhost/?theme=dark&project=missing');
  run('delete window.CARTA_MODEL;');
  const requests = [];
  ctx.fetch = async (url) => {
    requests.push(url);
    return { ok: true, json: async () => ({ projects: [{ id: 'alpha', name: 'Alpha' }], multiProject: true }) };
  };
  await run('loadProjects()');
  assert.deepEqual(requests, ['api/projects']);
  assert.equal(elements.get('#project-picker').hidden, false);
  assert.match(elements.get('#project-select').innerHTML, /Alpha/);
  assert.match(elements.get('#model-status').innerHTML, /Choose a project/);
  assert.equal(run('state.model'), null);
});

test('a projects folder with no child projects shows an empty state without requesting a model', async () => {
  const { run, ctx, elements } = viewer();
  run('delete window.CARTA_MODEL;');
  const requests = [];
  ctx.fetch = async (url) => {
    requests.push(url);
    return { ok: true, json: async () => ({ projects: [], multiProject: true }) };
  };
  await run('loadProjects()');
  assert.deepEqual(requests, ['api/projects']);
  assert.match(elements.get('#model-status').innerHTML, /No projects found/);
  assert.equal(elements.get('#project-select').disabled, true);
  assert.equal(run('state.model'), null);
});

test('initial project selection uses the URL or first project and preserves theme and architecture links', async () => {
  for (const requested of ['', '&project=beta']) {
    const { run, ctx } = viewer('http://localhost/?theme=dark' + requested + '#/server');
    run('delete window.CARTA_MODEL; setModel = (m) => { state.model = m; };');
    const requests = [];
    ctx.fetch = async (url) => {
      requests.push(url);
      if (url === 'api/projects') return { ok: true, json: async () => ({ projects: [{ id: 'alpha', name: 'Alpha' }, { id: 'beta', name: 'Beta' }], multiProject: true }) };
      return { status: 200, json: async () => ({ system: { name: 'Selected project' } }), headers: { get: () => 'etag' } };
    };
    await run('loadProjects()');
    const expected = requested ? 'beta' : 'alpha';
    assert.equal(new URL(requests[1], ctx.location).searchParams.get('project'), expected);
    assert.equal(ctx.location.searchParams.get('project'), expected);
    assert.equal(ctx.location.searchParams.get('theme'), 'dark');
    assert.equal(ctx.location.hash, '#/server');
  }
});

test('each browser tab keeps its own active project', async () => {
  const first = viewer('http://localhost/?project=alpha'), second = viewer('http://localhost/?project=beta');
  for (const tab of [first, second]) {
    tab.run(`delete window.CARTA_MODEL; state.projectMode = true; state.projects = [{ id: 'alpha', name: 'Alpha' }, { id: 'beta', name: 'Beta' }]; setModel = (m) => { state.model = m; };`);
    tab.ctx.fetch = async (url) => ({ status: 200, json: async () => ({ system: { name: new URL(url, tab.ctx.location).searchParams.get('project') } }), headers: { get: () => 'etag' } });
    await tab.run(`switchProject('${tab.ctx.location.searchParams.get('project')}', { push: false })`);
  }
  await first.run(`switchProject('beta')`);
  assert.equal(second.run('state.project'), 'beta');
  await second.run(`switchProject('alpha')`);
  assert.equal(first.run('state.project'), 'beta');
  assert.equal(first.run('state.model.system.name'), 'beta');
  assert.equal(first.ctx.location.searchParams.get('project'), 'beta');
});

test('switching during model JSON decoding ignores the old response and its ETag', async () => {
  const { run, ctx } = viewer('http://localhost/?project=alpha');
  run(`delete window.CARTA_MODEL; state.projectMode = true; state.project = 'alpha'; state.projects = [{ id: 'alpha', name: 'Alpha' }, { id: 'beta', name: 'Beta' }]; setModel = (m) => { state.model = m; };`);
  let decoded, decoding;
  const decodingStarted = new Promise((resolve) => { decoding = resolve; });
  ctx.fetch = async (url) => ({
    status: 200,
    json: () => url.includes('alpha') ? new Promise((resolve) => { decoded = resolve; decoding(); }) : Promise.resolve({ system: { name: 'Beta' } }),
    headers: { get: () => url.includes('alpha') ? 'alpha-etag' : 'beta-etag' },
  });
  const previous = run('poll()');
  await decodingStarted;
  await run(`switchProject('beta')`);
  decoded({ system: { name: 'Alpha' } });
  await previous;
  assert.equal(run('state.model.system.name'), 'Beta');
  assert.equal(run('state.etag'), 'beta-etag');
});

test('browser back changes the active project and restores its architecture URL', async () => {
  const { run, ctx } = viewer('http://localhost/?theme=dark&project=beta');
  run(`delete window.CARTA_MODEL; state.projectMode = true; state.project = 'beta'; state.projects = [{ id: 'alpha', name: 'Alpha' }, { id: 'beta', name: 'Beta' }]; setModel = (m) => { state.model = m; };`);
  let requested;
  ctx.fetch = async (url) => {
    requested = url;
    return { status: 200, json: async () => ({ system: { name: 'Alpha' } }), headers: { get: () => 'etag' } };
  };
  ctx.location.href = 'http://localhost/?theme=dark&project=alpha#/server';
  await run('restoreNavigation()');
  assert.equal(new URL(requested, ctx.location).searchParams.get('project'), 'alpha');
  assert.equal(run('state.project'), 'alpha');
  assert.equal(run('state.model.system.name'), 'Alpha');
  assert.equal(ctx.location.hash, '#/server');
});

test('dependency cycles group mutually dependent elements and ignore test-only imports', () => {
  const { run } = viewer();
  run(`
    var nodes = ['a', 'b', 'c', 'd', 'e'].map((key) => ({ key }));
    var edges = [['a', 'b'], ['b', 'c'], ['c', 'a'], ['c', 'd'], ['d', 'e']].map(([from, to]) => ({ from, to, weight: 1, tests: 0 }));
    edges.push({ from: 'e', to: 'd', weight: 2, tests: 2 });
  `);
  assert.equal(run('JSON.stringify(findCycles(nodes, edges))'), JSON.stringify([['a', 'b', 'c']]));
});

test('authorship separates agents, other authors, and uncommitted work', () => {
  const { run } = viewer();
  run(`state.model.git.commits.push({ hash: 'x', agent: 'Claude', time: '2026-09-26T10:00:00Z', changes: [{ path: 'client/main.ts', component: 'client', added: 40, deleted: 0 }] }); state.act = computeActivity();`);
  assert.equal(run(`JSON.stringify(authorship(state.act.commits, 'system'))`),
    JSON.stringify([['Claude', 40], ['No agent detected', 12], ['Uncommitted', 3]]));
  assert.equal(run(`JSON.stringify(authorship(state.act.commits, 'client'))`), JSON.stringify([['Claude', 40], ['Uncommitted', 3]]));
});

test('a hidden tab stops polling once it has a model', async () => {
  const { run, ctx } = viewer();
  let requests = 0;
  ctx.fetch = async () => { requests++; return { status: 304 }; };
  ctx.document.hidden = true;
  await run('poll()');
  assert.equal(requests, 0);
  ctx.document.hidden = false;
  await run('poll()');
  assert.equal(requests, 1);
});

test('names shortened for the zoomed-out map break at folder boundaries', () => {
  const { run } = viewer();
  run(`measure.measureText = (s) => ({ width: s.length * 10 });`);
  assert.equal(run(`tailText('internal/flow', 28, 650, 200)`), 'internal/flow');
  assert.equal(run(`tailText('apps/internal/journal/sqlite', 28, 650, 170)`), '…/journal/sqlite');
  assert.equal(run(`tailText('internal/averylongpackagename', 28, 650, 100)`), 'averylong…');
});

test('root component labels keep the complete file name', () => {
  const { run } = viewer();
  run(`
    const root = state.idx.components.get('server');
    root.path = '.'; root.files = [{ path: 'main.go', loc: 1 }];
    root.stats = { files: 1, loc: 1, testLoc: 0 }; state.model.relations = [];
  `);
  assert.match(run(`panelElement('server', true)`), />main\.go</);
});
