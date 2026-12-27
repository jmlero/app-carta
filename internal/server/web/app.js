// carta viewer: renders the app-carta model as a walkable C4 map.
// The model comes from window.CARTA_MODEL (static export) or /api/model (live).

const NS = 'http://www.w3.org/2000/svg';
const DAY = 864e5;
const FILE_PAGE = 30;
const WINDOWS = { now: 0, '1d': 1, '7d': 7, '30d': 30, '90d': 90 };
const WINDOW_LABEL = { now: 'uncommitted', '1d': 'last 24h', '7d': 'last 7 days', '30d': 'last 30 days', '90d': 'last 90 days' };
const LANG = { typescript: 'TypeScript', javascript: 'JavaScript', go: 'Go', python: 'Python', svelte: 'Svelte', vue: 'Vue' };
const SIZE = {
  container: [244, 108], component: [228, 100], outside: [204, 90], external: [192, 88],
};

const $ = (s) => document.querySelector(s);
const store = {
  get(k) { try { return localStorage.getItem(k); } catch { return null; } },
  set(k, v) { try { localStorage.setItem(k, v); } catch { /* storage unavailable */ } },
};

const state = {
  model: null, idx: null, act: null, graph: null,
  projects: [], projectMode: false, project: null,
  modelRequest: null, versionsRequest: null, pollTimer: null,
  liveModel: null, comparison: null, comparisonDiff: null, comparisonSide: null,
  comparisonLimits: {}, comparisonLoading: false, comparisonRequest: null,
  level: 'system', scope: null,  // scope: container id (level container) or component id (level component)
  selected: null,                // element key: container/component/external id, "file:<path>"
  focus: null,                   // commit hash highlighted on the map
  cycle: null,                   // element keys of the dependency cycle highlighted on the map
  hover: null,                   // node under the pointer
  panelTab: 'overview',
  fileQuery: '', fileLimit: FILE_PAGE, reviewKeys: null,
  win: WINDOWS[store.get('carta.window')] !== undefined ? store.get('carta.window') : '7d',
  view: { x: 0, y: 0, k: 1 },
  fitKey: null,
  etag: null,
  dragged: false,
};

// ---------------------------------------------------------------- utilities

function apiURL(path, query = {}) {
  const params = new URLSearchParams(query);
  if (state.projectMode && state.project) params.set('project', state.project);
  return path + (params.size ? '?' + params : '');
}

// now is the reference time: the scan time for a static snapshot, else the clock.
const now = () => (window.CARTA_MODEL && state.model ? Date.parse(state.model.generatedAt) : Date.now());
const fmt = (n) => Math.round(n).toLocaleString('en-US');
function compact(n) {
  if (n >= 1e6) return (n / 1e6).toFixed(n >= 1e7 ? 0 : 1).replace(/\.0$/, '') + 'M';
  if (n >= 1e3) return (n / 1e3).toFixed(n >= 1e4 ? 0 : 1).replace(/\.0$/, '') + 'k';
  return String(n);
}
const pct = (a, b) => (b ? Math.round((a * 100) / b) : 0) + '%';
const esc = (s) => String(s ?? '').replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));
function ago(t) {
  const s = (now() - Date.parse(t)) / 1000;
  if (s < 60) return 'just now';
  if (s < 3600) return Math.floor(s / 60) + 'm ago';
  if (s < 86400) return Math.floor(s / 3600) + 'h ago';
  if (s < 86400 * 30) return Math.floor(s / 86400) + 'd ago';
  return new Date(t).toLocaleDateString('en-US', { month: 'short', day: 'numeric' });
}
// shortLib trims hosting prefixes and major-version suffixes from library ids.
const shortLib = (l) => l.replace(/^(github\.com|gitlab\.com|golang\.org\/x|go\.[a-z]+\.org)\//, '').replace(/\/v\d+$/, '');
function el(tag, attrs = {}, parent) {
  const n = document.createElementNS(NS, tag);
  for (const [k, v] of Object.entries(attrs)) if (v !== undefined && v !== null) n.setAttribute(k, v);
  if (parent) parent.appendChild(n);
  return n;
}
function text(parent, x, y, str, cls, attrs = {}) {
  const t = el('text', { x, y, class: cls, ...attrs }, parent);
  t.textContent = str;
  return t;
}
const measure = document.createElement('canvas').getContext('2d');
function fitText(str, px, weight, maxW) {
  measure.font = `${weight} ${px}px system-ui, -apple-system, "Segoe UI", sans-serif`;
  if (measure.measureText(str).width <= maxW) return str;
  const fromStart = str.includes('/'); // keep the tail of paths
  let lo = 0, hi = str.length;
  while (lo < hi) {
    const mid = Math.ceil((lo + hi) / 2);
    const cand = fromStart ? '…' + str.slice(str.length - mid) : str.slice(0, mid) + '…';
    if (measure.measureText(cand).width <= maxW) lo = mid; else hi = mid - 1;
  }
  return fromStart ? '…' + str.slice(str.length - lo) : str.slice(0, lo) + '…';
}
// tailText shortens a path to its last folders, which tell siblings apart.
function tailText(str, px, weight, maxW) {
  const parts = str.split('/');
  for (let i = 0; i < parts.length; i++) {
    const cand = (i ? '…/' : '') + parts.slice(i).join('/');
    if (textWidth(cand, px, weight) <= maxW) return cand;
  }
  return fitText(parts[parts.length - 1], px, weight, maxW);
}
function textWidth(str, px, weight) {
  measure.font = `${weight} ${px}px system-ui, -apple-system, "Segoe UI", sans-serif`;
  return measure.measureText(str).width;
}

// ---------------------------------------------------------------- model index & activity

function buildIndex(m) {
  const idx = { containers: new Map(), components: new Map(), externals: new Map(), files: new Map(), contOf: new Map() };
  for (const c of m.containers) {
    idx.containers.set(c.id, c);
    for (const comp of c.components) {
      idx.components.set(comp.id, comp);
      idx.contOf.set(comp.id, c);
      for (const f of comp.files) idx.files.set(f.path, { file: f, comp });
    }
  }
  for (const e of m.externals) idx.externals.set(e.id, e);
  return idx;
}

const blank = () => ({ added: 0, deleted: 0, changedFiles: 0, newFiles: 0, commits: 0, agentAdded: 0 });

function computeActivity() {
  const m = state.model;
  const commits = m.git?.commits ?? [];
  const at = now(), duration = WINDOWS[state.win] * DAY;
  const since = duration ? at - duration : Infinity;
  // Even an unchanged model needs a new chart at midnight or when a commit ages out.
  let expires = duration ? new Date(at).setHours(24, 0, 0, 0) : Infinity;
  const inWin = commits.filter((c) => {
    if (c.worktree) return true;
    const time = Date.parse(c.time);
    if (!Number.isFinite(time) || time < since) return false;
    expires = Math.min(expires, time + duration + 1);
    return true;
  });
  const act = { since, expires, commits: inWin, comp: new Map(), cont: new Map(), file: new Map(), total: blank(), agents: new Map(), live: new Set(), liveFiles: new Set() };
  const get = (map, k) => { let d = map.get(k); if (!d) map.set(k, (d = blank())); return d; };
  for (const c of inWin) {
    const seen = new Set();
    for (const ch of c.changes) {
      const contId = state.idx.contOf.get(ch.component)?.id || '?';
      const file = get(act.file, ch.path);
      const first = !file.path;
      if (first) { file.path = ch.path; file.component = ch.component; }
      for (const t of [get(act.comp, ch.component || '?'), get(act.cont, contId), file, act.total]) {
        t.added += ch.added; t.deleted += ch.deleted;
        if (first) t.changedFiles++;
        if (ch.new) t.newFiles++;
        if (c.agent) t.agentAdded += ch.added;
        if (!c.worktree && !seen.has(t)) { t.commits++; seen.add(t); }
      }
      if (c.agent) act.agents.set(c.agent, (act.agents.get(c.agent) || 0) + ch.added);
      if (c.worktree) { act.live.add(ch.component); act.live.add(contId); act.liveFiles.add(ch.path); }
    }
  }
  const b = m.baselines?.find((x) => x.window === state.win);
  act.baseline = b && b.rev ? {
    rev: b.rev, time: b.time,
    components: new Set(b.components), externals: new Set(b.externals), relations: b.relations,
  } : null;
  act.youngRepo = !!b && !b.rev;
  return act;
}

// isNew tells whether an element did not exist at the start of the window.
function isNew(key) {
  if (state.comparisonSide) return state.comparisonSide === 'to' && versionChange(key) === 'added';
  const b = state.act.baseline;
  if (!b) return false;
  const { idx } = state;
  if (idx.externals.has(key)) return !b.externals.has(key);
  if (idx.containers.has(key)) return idx.containers.get(key).components.every((c) => !b.components.has(c.id));
  if (idx.components.has(key)) return !b.components.has(key);
  return false;
}

function deltaOf(key) {
  const a = state.act;
  if (key === 'system') return a.total;
  if (key.startsWith('file:')) return a.file.get(key.slice(5)) || blank();
  if (state.idx.containers.has(key)) return a.cont.get(key) || blank();
  return a.comp.get(key) || blank();
}

function isLive(key) {
  if (key.startsWith('file:')) return state.act.liveFiles.has(key.slice(5));
  return state.act.live.has(key);
}

// changeMatches tells whether a change belongs to an element.
function changeMatches(ch, key) {
  if (key === 'system') return true;
  if (key.startsWith('file:')) return ch.path === key.slice(5);
  if (state.idx.containers.has(key)) return state.idx.contOf.get(ch.component)?.id === key;
  return ch.component === key;
}

function changedFiles(key, query = '') {
  const q = query.trim().toLowerCase();
  return [...state.act.file.values()]
    .filter((f) => changeMatches(f, key) && (!q || f.path.toLowerCase().includes(q)))
    .sort((a, b) => (b.added + b.deleted) - (a.added + a.deleted) || a.path.localeCompare(b.path));
}

function elementInfo(key) {
  const { idx, model } = state;
  if (key === 'system') return { type: 'system', name: model.system.name, stats: model.totals };
  if (key.startsWith('file:')) {
    const f = idx.files.get(key.slice(5));
    return f && { type: 'file', name: f.file.path.split('/').pop(), data: f.file, comp: f.comp };
  }
  if (idx.containers.has(key)) return { type: 'container', name: idx.containers.get(key).name, data: idx.containers.get(key), stats: idx.containers.get(key).stats };
  if (idx.components.has(key)) return { type: 'component', name: idx.components.get(key).name, data: idx.components.get(key), stats: idx.components.get(key).stats };
  if (idx.externals.has(key)) return { type: 'external', name: idx.externals.get(key).name, data: idx.externals.get(key) };
  return null;
}

// ---------------------------------------------------------------- graphs per level

// nodeKeyFor maps a relation endpoint to the node that represents it at the
// current level (a component rolls up into its container when outside scope).
function rollup(id, scopeContainer) {
  const { idx } = state;
  if (idx.externals.has(id)) return id;
  if (idx.containers.has(id)) return id;
  const c = idx.contOf.get(id);
  if (!c) return null;
  if (scopeContainer && c.id === scopeContainer) return id;
  return c.id;
}

// rollEdges aggregates component relations into the edges shown at the
// current level. Tests and docs import everything; their edges are skipped.
function rollEdges(relations) {
  const { idx } = state;
  const edges = new Map();
  const c = state.level === 'system' ? null : idx.containers.get(state.scope);
  const inside = new Set(c ? c.components.map((x) => x.id) : []);
  for (const r of relations) {
    if (idx.components.get(r.from)?.role) continue;
    const from = rollup(r.from, c?.id), to = rollup(r.to, c?.id);
    if (!from || !to || from === to) continue;
    if (c && to === c.id && inside.has(from)) continue; // importing its own package by name
    if (c && !inside.has(from) && !inside.has(to)) continue;
    const k = from + '\u0000' + to;
    const e = edges.get(k) || { from, to, weight: 0, tests: 0 };
    e.weight += r.weight;
    e.tests += r.tests || 0;
    edges.set(k, e);
  }
  return edges;
}

// findCycles returns groups of elements that all depend on each other,
// directly or not (Tarjan's strongly connected components). Imports made only
// by tests do not couple the product, so they do not count.
function findCycles(nodes, edges) {
  const out = new Map(nodes.map((n) => [n.key, []]));
  for (const e of edges) if (e.weight > e.tests && out.has(e.from) && out.has(e.to)) out.get(e.from).push(e.to);
  const index = new Map(), low = new Map(), open = [], cycles = [];
  const visit = (k) => {
    index.set(k, index.size); low.set(k, index.get(k)); open.push(k);
    for (const t of out.get(k)) {
      if (!index.has(t)) { visit(t); low.set(k, Math.min(low.get(k), low.get(t))); }
      else if (open.includes(t)) low.set(k, Math.min(low.get(k), index.get(t)));
    }
    if (low.get(k) !== index.get(k)) return;
    const group = open.splice(open.indexOf(k));
    if (group.length > 1) cycles.push(group.sort());
  };
  for (const n of nodes) if (!index.has(n.key)) visit(n.key);
  return cycles.sort((a, b) => b.length - a.length);
}

function buildGraph() {
  const { model, idx } = state;
  const edges = rollEdges(model.relations);
  const base = state.comparisonSide ? rollEdges(otherVersionRelations()) : state.act.baseline ? rollEdges(state.act.baseline.relations) : null;
  for (const [k, e] of edges) {
    e.isNew = !!base && !base.has(k) && state.comparisonSide !== 'from';
    e.isRemoved = !!base && !base.has(k) && state.comparisonSide === 'from';
  }
  const removed = base && !state.comparisonSide ? [...base.entries()].filter(([k]) => !edges.has(k)).map(([, e]) => e) : [];

  if (state.level === 'system') {
    const nodes = model.containers.map((c) => ({ key: c.id, type: 'container', data: c, w: SIZE.container[0], h: SIZE.container[1] }));
    const used = new Set([...edges.values()].map((e) => e.to).filter((k) => idx.externals.has(k)));
    for (const e of model.externals) if (used.has(e.id)) nodes.push({ key: e.id, type: 'external', data: e, w: SIZE.external[0], h: SIZE.external[1], pin: 'bottom' });
    return { nodes, edges: [...edges.values()], removed, boundary: { name: model.system.name, kind: 'Software system' } };
  }

  const c = idx.containers.get(state.scope);
  const ordered = [...c.components].sort((a, b) => (a.role ? 1 : 0) - (b.role ? 1 : 0));
  const nodes = ordered.map((comp) => ({ key: comp.id, type: 'component', data: comp, w: SIZE.component[0], h: SIZE.component[1] }));
  const inside = new Set(c.components.map((x) => x.id));
  const outsiders = new Map();
  for (const e of edges.values()) {
    for (const [k, dir] of [[e.from, 'in'], [e.to, 'out']]) {
      if (inside.has(k)) continue;
      const o = outsiders.get(k) || new Set();
      o.add(dir);
      outsiders.set(k, o);
    }
  }
  for (const [k, dirs] of outsiders) {
    if (idx.externals.has(k)) {
      nodes.push({ key: k, type: 'external', data: idx.externals.get(k), w: SIZE.external[0], h: SIZE.external[1], pin: 'bottom' });
    } else {
      const oc = idx.containers.get(k);
      nodes.push({ key: k, type: 'container', outside: true, data: oc, w: SIZE.outside[0], h: SIZE.outside[1], pin: dirs.has('out') ? 'bottom' : 'top' });
    }
  }
  return { nodes, edges: [...edges.values()], removed, boundary: { name: c.name, kind: 'Container · ' + c.technology } };
}

// ---------------------------------------------------------------- layered layout

function layout(nodes, edges) {
  const inner = nodes.filter((n) => !n.pin);
  const innerKeys = new Set(inner.map((n) => n.key));
  const out = new Map(inner.map((n) => [n.key, []]));
  const degree = new Map(inner.map((n) => [n.key, 0]));
  for (const e of edges) {
    if (innerKeys.has(e.from) && innerKeys.has(e.to)) {
      out.get(e.from).push(e.to);
      degree.set(e.from, degree.get(e.from) + 1);
      degree.set(e.to, degree.get(e.to) + 1);
    }
  }

  // Break cycles: DFS from the nodes with fewest incoming edges; back edges flip.
  const indeg = new Map(inner.map((n) => [n.key, 0]));
  for (const ts of out.values()) for (const t of ts) indeg.set(t, indeg.get(t) + 1);
  const mark = new Map(), back = new Set();
  const visit = (k) => {
    mark.set(k, 1);
    for (const t of out.get(k)) {
      if (mark.get(t) === 1) back.add(k + '\u0000' + t);
      else if (!mark.get(t)) visit(t);
    }
    mark.set(k, 2);
  };
  for (const n of [...inner].sort((a, b) => indeg.get(a.key) - indeg.get(b.key))) if (!mark.get(n.key)) visit(n.key);
  const dag = new Map(inner.map((n) => [n.key, []]));
  const origin = new Map(); // dag edge → original edge key
  for (const [k, ts] of out) {
    for (const t of ts) {
      const key = k + '\u0000' + t;
      const [u, v] = back.has(key) ? [t, k] : [k, t];
      if (dag.get(u).includes(v)) continue;
      dag.get(u).push(v);
      origin.set(u + '\u0000' + v, key);
    }
  }

  // Transitive reduction of the DAG: u→w is implied when u→v→…→w exists.
  // Implied edges stay out of the layout and are drawn on demand.
  const implied = new Set();
  for (const [u, vs] of dag) {
    for (const w of vs) {
      const seen = new Set();
      const stack = vs.filter((v) => v !== w);
      while (stack.length) {
        const v = stack.pop();
        if (v === w) {
          // Edges closing a cycle always stay visible: cycles matter.
          if (!back.has(origin.get(u + '\u0000' + w))) implied.add(origin.get(u + '\u0000' + w));
          break;
        }
        if (seen.has(v)) continue;
        seen.add(v);
        stack.push(...dag.get(v));
      }
    }
  }
  for (const [u, vs] of dag) dag.set(u, vs.filter((w) => !implied.has(origin.get(u + '\u0000' + w))));

  // Ranks: entry points at the top (longest path from sources), shared
  // dependencies at the bottom (sinks sink to the last row).
  const anyDeg = new Map(nodes.map((n) => [n.key, 0]));
  const pinDir = new Map(inner.map((n) => [n.key, new Set()]));
  const pinOf = new Map(nodes.map((n) => [n.key, n.pin]));
  for (const e of edges) {
    if (!anyDeg.has(e.from) || !anyDeg.has(e.to)) continue;
    anyDeg.set(e.from, anyDeg.get(e.from) + 1);
    anyDeg.set(e.to, anyDeg.get(e.to) + 1);
    if (pinDir.has(e.from) && pinOf.get(e.to)) pinDir.get(e.from).add(pinOf.get(e.to));
    if (pinDir.has(e.to) && pinOf.get(e.from)) pinDir.get(e.to).add(pinOf.get(e.from));
  }
  const rank = new Map();
  const ind = new Map(inner.map((n) => [n.key, 0]));
  for (const ts of dag.values()) for (const t of ts) ind.set(t, ind.get(t) + 1);
  const connected = inner.filter((n) => degree.get(n.key) > 0);
  const queue = connected.filter((n) => ind.get(n.key) === 0).map((n) => n.key);
  queue.forEach((k) => rank.set(k, 0));
  const topo = [];
  while (queue.length) {
    const k = queue.shift();
    topo.push(k);
    for (const t of dag.get(k)) {
      rank.set(t, Math.max(rank.get(t) ?? 0, rank.get(k) + 1));
      ind.set(t, ind.get(t) - 1);
      if (ind.get(t) === 0) queue.push(t);
    }
  }
  let maxRank = connected.length ? Math.max(...connected.map((n) => rank.get(n.key))) : 0;
  for (const k of topo) if (!dag.get(k).length) rank.set(k, maxRank);

  // Nodes linked only to outside nodes sit next to them; unlinked nodes fill
  // the emptiest rows.
  const rowCount = () => { const c = new Array(maxRank + 1).fill(0); for (const v of rank.values()) if (v >= 0 && v <= maxRank) c[v]++; return c; };
  for (const n of inner) {
    if (degree.get(n.key) > 0 || anyDeg.get(n.key) === 0) continue;
    rank.set(n.key, pinDir.get(n.key).has('bottom') || !pinDir.get(n.key).has('top') ? maxRank : 0);
  }
  const isolated = inner.filter((n) => anyDeg.get(n.key) === 0);
  const cap = Math.max(4, ...rowCount());
  for (const n of isolated) {
    const counts = rowCount();
    let best = counts.indexOf(Math.min(...counts));
    if (counts[best] >= cap) { maxRank++; best = maxRank; }
    rank.set(n.key, best);
  }
  for (const n of nodes) {
    if (n.pin === 'top') rank.set(n.key, -1);
    if (n.pin === 'bottom') rank.set(n.key, maxRank + 1);
  }
  const minRank = Math.min(...nodes.map((n) => rank.get(n.key)));

  // Layers with dummy nodes for edges spanning several ranks.
  const items = new Map();
  const layers = [];
  for (const n of nodes) {
    const r = rank.get(n.key) - minRank;
    const it = { key: n.key, w: n.w, h: n.h, rank: r, node: n };
    items.set(n.key, it);
    (layers[r] ||= []).push(it);
  }
  for (let r = 0; r < layers.length; r++) layers[r] ||= [];
  const segs = [];
  const upN = new Map(), downN = new Map();
  const link = (a, b) => {
    (downN.get(a) || downN.set(a, []).get(a)).push(b);
    (upN.get(b) || upN.set(b, []).get(b)).push(a);
  };
  let dummyId = 0;
  const direct = [];
  for (const e of edges) {
    let u = items.get(e.from), v = items.get(e.to);
    if (!u || !v) continue;
    if (implied.has(e.from + '\u0000' + e.to)) { direct.push(e); continue; }
    let rev = false;
    if (u.rank > v.rank) { [u, v] = [v, u]; rev = true; }
    const chain = [u.key];
    for (let r = u.rank + 1; r < v.rank; r++) {
      const d = { key: 'd' + dummyId++, w: 14, h: 0, rank: r, dummy: true };
      items.set(d.key, d);
      layers[r].push(d);
      chain.push(d.key);
    }
    chain.push(v.key);
    for (let i = 0; i + 1 < chain.length; i++) if (items.get(chain[i]).rank !== items.get(chain[i + 1]).rank) link(chain[i], chain[i + 1]);
    segs.push({ e, chain, rev, flat: u.rank === v.rank });
  }

  // Order within layers: barycenter sweeps, keeping the fewest crossings.
  const pos = new Map();
  const reindex = () => layers.forEach((l) => l.forEach((it, i) => pos.set(it.key, i)));
  reindex();
  const crossings = () => {
    let c = 0;
    for (let r = 0; r + 1 < layers.length; r++) {
      const es = [];
      for (const it of layers[r]) for (const t of downN.get(it.key) || []) es.push([pos.get(it.key), pos.get(t)]);
      for (let i = 0; i < es.length; i++) for (let j = i + 1; j < es.length; j++) {
        if ((es[i][0] - es[j][0]) * (es[i][1] - es[j][1]) < 0) c++;
      }
    }
    return c;
  };
  const sweep = (down) => {
    const order = down ? layers.map((_, i) => i).slice(1) : layers.map((_, i) => i).reverse().slice(1);
    for (const r of order) {
      const nb = down ? upN : downN;
      for (const it of layers[r]) {
        const ns = nb.get(it.key) || [];
        it.bc = ns.length ? ns.reduce((s, k) => s + pos.get(k), 0) / ns.length : pos.get(it.key);
      }
      layers[r].sort((a, b) => a.bc - b.bc);
      layers[r].forEach((it, i) => pos.set(it.key, i));
    }
  };
  let best = layers.map((l) => [...l]), bestC = crossings();
  for (let i = 0; i < 12 && bestC > 0; i++) {
    sweep(i % 2 === 0);
    const c = crossings();
    if (c < bestC) { bestC = c; best = layers.map((l) => [...l]); }
  }
  best.forEach((l, r) => { layers[r] = l; });
  reindex();

  // Horizontal positions: pull towards neighbours, then resolve overlaps.
  const sep = (a, b) => a.w / 2 + b.w / 2 + (a.dummy && b.dummy ? 10 : a.dummy || b.dummy ? 20 : 36);
  for (const l of layers) {
    let x = 0;
    l.forEach((it, i) => { if (i) x += sep(l[i - 1], it); it.x = x; });
  }
  const widest = Math.max(...layers.map((l) => (l.length ? l[l.length - 1].x : 0)));
  for (const l of layers) {
    const off = (widest - (l.length ? l[l.length - 1].x : 0)) / 2;
    l.forEach((it) => { it.x += off; });
  }
  const place = (l, desired) => {
    const n = l.length;
    if (!n) return;
    const L = new Array(n), R = new Array(n);
    L[0] = desired[0];
    for (let i = 1; i < n; i++) L[i] = Math.max(desired[i], L[i - 1] + sep(l[i - 1], l[i]));
    R[n - 1] = desired[n - 1];
    for (let i = n - 2; i >= 0; i--) R[i] = Math.min(desired[i], R[i + 1] - sep(l[i], l[i + 1]));
    l.forEach((it, i) => { it.x = (L[i] + R[i]) / 2; });
  };
  for (let iter = 0; iter < 16; iter++) {
    const down = iter % 2 === 0;
    const order = down ? layers.map((_, i) => i) : layers.map((_, i) => i).reverse();
    for (const r of order) {
      const l = layers[r];
      const desired = l.map((it) => {
        const ns = [...(upN.get(it.key) || []), ...(downN.get(it.key) || [])];
        if (!ns.length) return it.x;
        const avg = ns.reduce((s, k) => s + items.get(k).x, 0) / ns.length;
        return it.dummy ? avg : it.x * 0.3 + avg * 0.7;
      });
      place(l, desired);
    }
  }

  // Vertical positions. Deep graphs use tighter rows, to stay readable.
  const V_GAP = Math.max(40, Math.min(64, 76 - 6 * layers.length));
  let minX = Infinity, maxX = -Infinity;
  for (const it of items.values()) { minX = Math.min(minX, it.x - it.w / 2); maxX = Math.max(maxX, it.x + it.w / 2); }
  let y = 0;
  const rowTop = [];
  for (const l of layers) {
    const h = Math.max(20, ...l.filter((it) => !it.dummy).map((it) => it.h));
    rowTop.push(y);
    for (const it of l) { it.x -= minX; it.cy = y + h / 2; }
    y += h + V_GAP;
  }
  const height = y - V_GAP;

  // Edge routes, with ports spread along the node's bottom and top sides.
  const ports = new Map();
  const addPort = (key, side, seg, otherKey) => {
    const k = key + side;
    (ports.get(k) || ports.set(k, []).get(k)).push({ seg, otherKey });
  };
  for (const s of segs) {
    if (s.flat) continue;
    addPort(s.chain[0], 'b', s, s.chain[1]);
    addPort(s.chain[s.chain.length - 1], 't', s, s.chain[s.chain.length - 2]);
  }
  const portX = new Map();
  for (const [k, list] of ports) {
    const it = items.get(k.slice(0, -1));
    list.sort((a, b) => items.get(a.otherKey).x - items.get(b.otherKey).x);
    const spread = Math.min(18, (it.w * 0.6) / Math.max(1, list.length));
    list.forEach((p, i) => portX.set(p.seg.chain.join('|') + k.slice(-1), it.x + (i - (list.length - 1) / 2) * spread));
  }
  const routes = segs.map((s) => {
    const its = s.chain.map((k) => items.get(k));
    const first = its[0], last = its[its.length - 1];
    let pts;
    if (s.flat) {
      const [a, b] = first.x < last.x ? [first, last] : [last, first];
      pts = [[a.x + a.w / 2, a.cy], [b.x - b.w / 2, b.cy]];
      if (a !== first) pts.reverse();
    } else {
      const id = s.chain.join('|');
      pts = [[portX.get(id + 'b'), first.cy + first.h / 2]];
      for (const d of its.slice(1, -1)) pts.push([d.x, d.cy]);
      pts.push([portX.get(id + 't'), last.cy - last.h / 2]);
      if (s.rev) pts.reverse();
    }
    return { e: s.e, pts, flat: s.flat };
  });
  for (const e of direct) {
    const a = items.get(e.from), b = items.get(e.to);
    const pts = a.cy <= b.cy ? [[a.x, a.cy + a.h / 2], [b.x, b.cy - b.h / 2]] : [[a.x, a.cy - a.h / 2], [b.x, b.cy + b.h / 2]];
    routes.push({ e, pts, implied: true });
  }

  const pos2 = new Map();
  for (const n of nodes) {
    const it = items.get(n.key);
    pos2.set(n.key, { x: it.x - n.w / 2, y: it.cy - n.h / 2, w: n.w, h: n.h });
  }
  return { pos: pos2, routes, width: maxX - minX, height };
}

// Reuse the same dependency layout in either direction, choosing the one
// that gives the nodes more space at the current canvas dimensions.
function graphLayout(nodes, edges, width, height) {
  const vertical = { ...layout(nodes, edges), horizontal: false };
  const rotated = layout(nodes.map((n) => ({ ...n, w: n.h, h: n.w })), edges);
  const horizontal = {
    width: rotated.height, height: rotated.width, horizontal: true,
    pos: new Map([...rotated.pos].map(([k, p]) => [k, { x: p.y, y: p.x, w: p.h, h: p.w }])),
    routes: rotated.routes.map((r) => ({ ...r, pts: r.pts.map(([x, y]) => [y, x]) })),
  };
  const scale = (l) => Math.min((width - 64) / (l.width + 60), (height - 56) / (l.height + 66), 1.15);
  return scale(horizontal) > scale(vertical) * 1.08 ? horizontal : vertical;
}

function curve(pts, horizontal = false) {
  let d = `M${pts[0][0].toFixed(1)},${pts[0][1].toFixed(1)}`;
  for (let i = 1; i < pts.length; i++) {
    const [x0, y0] = pts[i - 1], [x1, y1] = pts[i];
    if (horizontal) {
      const mx = (x0 + x1) / 2;
      d += ` C${mx.toFixed(1)},${y0.toFixed(1)} ${mx.toFixed(1)},${y1.toFixed(1)} ${x1.toFixed(1)},${y1.toFixed(1)}`;
      continue;
    }
    if (Math.abs(y1 - y0) < 1) { d += ` L${x1.toFixed(1)},${y1.toFixed(1)}`; continue; }
    const my = (y0 + y1) / 2;
    d += ` C${x0.toFixed(1)},${my.toFixed(1)} ${x1.toFixed(1)},${my.toFixed(1)} ${x1.toFixed(1)},${y1.toFixed(1)}`;
  }
  return d;
}

// ---------------------------------------------------------------- map rendering

const ICONS = {
  web: 'M2 3.5h12v9H2z M2 6h12 M4 4.7h.01 M5.6 4.7h.01',
  service: 'M2.5 2.5h11v4.5h-11z M2.5 9h11v4.5h-11z M5 4.75h.01 M5 11.25h.01',
  cli: 'M2 3h12v10H2z M4.5 6.5l2 1.5-2 1.5 M8 10h3.5',
  library: 'M3 2.5h7.5a2 2 0 0 1 2 2v9H5a2 2 0 0 1-2-2z M3 11.5a2 2 0 0 1 2-2h7.5',
  app: 'M2 3h12v10H2z M2 5.5h12',
  component: 'M4 2.5h9.5v11H4z M2 5h4v2H2z M2 9h4v2H2z',
  external: 'M8 2a6 6 0 1 0 0 12A6 6 0 0 0 8 2z M2 8h12 M8 2c2 2 2 10 0 12 M8 2c-2 2-2 10 0 12',
  queue: 'M2 5h12v6H2z M5 5v6 M8 5v6 M11 5v6',
};

function renderMap() {
  const svg = $('#map');
  svg.innerHTML = '';
  const defs = el('defs', {}, svg);
  for (const [id, cls] of [['arrow', 'arrowhead'], ['arrow-hl', 'arrowhead-hl'], ['arrow-new', 'arrowhead-new'], ['arrow-removed', 'arrowhead-removed']]) {
    const mk = el('marker', { id, viewBox: '0 0 10 10', refX: 9, refY: 5, markerWidth: 7, markerHeight: 7, orient: 'auto-start-reverse' }, defs);
    el('path', { d: 'M0,1 L10,5 L0,9 z', class: cls }, mk);
  }
  const vp = el('g', { class: 'viewport' }, svg);
  const inner = el('g', { class: 'view' }, vp);
  let size;
  if (state.level === 'component') size = renderTreemap(inner);
  else size = renderGraph(inner);
  state.size = size;
  const key = state.level + '|' + state.scope + '|' + size.key;
  if (key !== state.fitKey) { state.fitKey = key; inner.classList.add('fade-in'); fit(); } else applyView();
  state.hover = null;
  syncMap();
  renderLegend();
}

// syncMap shows the selection and highlights on the map already drawn.
function syncMap() {
  const root = $('#map .view');
  if (!root) return;
  const focus = focusSet(), cycle = state.cycle && new Set(state.cycle);
  const review = state.panelTab === 'files' ? state.reviewKeys : null;
  root.classList.toggle('dimmed', !!(focus || cycle || review?.size));
  for (const n of root.querySelectorAll('[data-key]')) {
    const key = n.dataset.key, touched = !!focus?.has(key);
    n.classList.toggle('selected', state.selected === key);
    n.classList.toggle('touched', touched);
    n.classList.toggle('hl', touched || !!cycle?.has(key) || !!review?.has(key));
  }
  for (const e of root.querySelectorAll('.edge')) {
    const { from, to } = e.dataset;
    e.classList.toggle('hl', !!cycle?.has(from) && cycle.has(to));
    e.classList.toggle('review-link', !!review?.has(from) && review.has(to));
  }
  if (state.hover) highlight(state.hover);
}

function renderGraph(root) {
  const g = buildGraph();
  g.cycles = findCycles(g.nodes, g.edges);
  state.graph = g;
  $('#map-summary').textContent = `${g.nodes.length} element${g.nodes.length === 1 ? '' : 's'} · ${g.edges.length} ${g.edges.length === 1 ? 'dependency' : 'dependencies'}` +
    (g.cycles.length ? ` · ${g.cycles.length} cycle${g.cycles.length === 1 ? '' : 's'}` : '');
  if (!g.nodes.length) {
    text(root, 240, 14, 'No supported source files found', 'empty-state', { 'text-anchor': 'middle' });
    text(root, 240, 40, 'Carta maps Go, Python, TypeScript, JavaScript, Svelte and Vue.', 'empty-state', { 'text-anchor': 'middle' });
    return { width: 480, height: 54, key: 'empty' };
  }
  const canvas = $('#canvas');
  const L = graphLayout(g.nodes, g.edges, canvas.clientWidth, canvas.clientHeight);
  const inner = g.nodes.filter((n) => !n.pin);
  if (inner.length) {
    let x0 = Infinity, y0 = Infinity, x1 = -Infinity, y1 = -Infinity;
    for (const n of inner) {
      const p = L.pos.get(n.key);
      x0 = Math.min(x0, p.x); y0 = Math.min(y0, p.y); x1 = Math.max(x1, p.x + p.w); y1 = Math.max(y1, p.y + p.h);
    }
    const b = el('g', { class: 'boundary' }, root);
    el('rect', { x: x0 - 28, y: y0 - 46, width: x1 - x0 + 56, height: y1 - y0 + 74, rx: 16 }, b);
    const t = text(b, x0 - 12, y0 - 22, g.boundary.name, 'bname');
    t.appendChild(Object.assign(document.createElementNS(NS, 'tspan'), { textContent: '  ' + g.boundary.kind })).setAttribute('class', 'bkind');
  }
  const maxAdded = Math.max(1, ...g.nodes.map((n) => (n.type === 'external' ? 0 : deltaOf(n.key).added)));
  const edgeLayer = el('g', {}, root);
  const nodeLayer = el('g', {}, root);
  for (const r of L.routes) {
    const cls = ['edge'];
    if (r.implied && !r.e.isNew && !r.e.isRemoved) cls.push('implied');
    if (r.e.isNew) cls.push('new');
    if (r.e.isRemoved) cls.push('removed');
    const eg = el('g', { class: cls.join(' '), 'data-from': r.e.from, 'data-to': r.e.to }, edgeLayer);
    const d = curve(r.pts, L.horizontal);
    const marker = r.e.isNew ? 'url(#arrow-new)' : r.e.isRemoved ? 'url(#arrow-removed)' : 'url(#arrow)';
    el('path', { d, class: 'line', 'marker-end': marker, 'stroke-width': (1.2 + Math.min(2.3, Math.log2(r.e.weight) * 0.6)).toFixed(2) }, eg);
    el('path', { d, class: 'hitline' }, eg);
    eg.addEventListener('mouseenter', (ev) => { eg.querySelector('.line').setAttribute('marker-end', 'url(#arrow-hl)'); showTip(ev, edgeTip(r.e)); });
    eg.addEventListener('mousemove', moveTip);
    eg.addEventListener('mouseleave', () => { eg.querySelector('.line').setAttribute('marker-end', marker); hideTip(); });
  }
  for (const n of g.nodes) drawNode(nodeLayer, n, L.pos.get(n.key), maxAdded);
  root.classList.add('hide-implied'); // implied edges appear when a node is highlighted
  return { width: L.width, height: L.height + 20, top: inner.length ? -46 : 0, key: L.horizontal + ':' + g.nodes.map((n) => n.key).join(',') };
}

function focusSet() {
  if (!state.focus) return null;
  const c = state.act.commits.find((x) => x.hash === state.focus);
  return c ? touchedKeys(c.changes) : null;
}

function touchedKeys(changes) {
  const s = new Set();
  for (const ch of changes) {
    s.add('file:' + ch.path);
    if (ch.component) { s.add(ch.component); const ct = state.idx.contOf.get(ch.component); if (ct) s.add(ct.id); }
  }
  return s;
}

function drawNode(parent, n, p, maxAdded) {
  const { w, h } = p;
  const cls = ['node', n.type];
  const change = versionChange(n.key);
  if (change) cls.push('version-' + change);
  if (n.outside) cls.push('outside');
  if (n.type === 'external') cls.push('outside');
  if (n.data.role) cls.push('support');
  const g = el('g', { class: cls.join(' '), transform: `translate(${p.x.toFixed(1)},${p.y.toFixed(1)})`, 'data-key': n.key, tabindex: 0, role: 'button', 'aria-label': `${n.data.name}, ${n.type}. Enter to inspect.` }, parent);
  const d = n.type === 'external' ? blank() : deltaOf(n.key);
  const share = d.added / maxAdded;
  const isDb = n.type === 'external' && n.data.kind === 'database';
  if (isDb) {
    const e = 10;
    const shape = `M0,${e} A${w / 2},${e} 0 0 1 ${w},${e} V${h - e} A${w / 2},${e} 0 0 1 0,${h - e} Z`;
    el('path', { d: shape, class: 'box' }, g);
    el('path', { d: `M0,${e} A${w / 2},${e} 0 0 0 ${w},${e}`, class: 'box', fill: 'none' }, g);
  } else {
    el('rect', { width: w, height: h, rx: 12, class: 'box' }, g);
    if (d.added > 0) el('rect', { width: w, height: h, rx: 12, class: 'tint', 'fill-opacity': (0.02 + 0.07 * Math.sqrt(share)).toFixed(3) }, g);
  }
  const top = isDb ? 30 : 22;
  let kind, name = n.data.name, stats;
  if (n.type === 'external') {
    kind = { database: 'Database', queue: 'Queue', system: 'External system' }[n.data.kind] || 'External';
    stats = 'via ' + n.data.libraries.map(shortLib).join(', ');
  } else if (n.type === 'container') {
    kind = n.outside ? 'Container' : 'Container · ' + n.data.technology;
    stats = `${compact(n.data.stats.loc)} LOC · ${fmt(n.data.stats.files)} file${n.data.stats.files === 1 ? '' : 's'}`;
    const nc = n.data.components.length;
    if (!n.outside && nc) stats += ` · ${nc} component${nc === 1 ? '' : 's'}`;
  } else {
    kind = ({ test: 'Tests', docs: 'Docs & examples' }[n.data.role] || 'Component') + ' · ' + (LANG[n.data.language] || n.data.language);
    stats = `${compact(n.data.stats.loc)} LOC · ${fmt(n.data.stats.files)} ${n.data.stats.files === 1 ? 'file' : 'files'}`;
    if (n.data.stats.testLoc) stats += ` · ${pct(n.data.stats.testLoc, n.data.stats.loc)} tests`;
  }
  const iconKey = n.type === 'external' ? (n.data.kind === 'queue' ? 'queue' : n.data.kind === 'database' ? null : 'external') : n.type === 'component' ? 'component' : n.data.shape;
  const fresh = isNew(n.key);
  let rightEdge = w - 14;
  if (iconKey && ICONS[iconKey]) {
    el('path', { d: ICONS[iconKey], class: 'icon', transform: `translate(${w - 30},${top - 13})` }, g);
    rightEdge = w - 36;
  }
  if (fresh || change === 'removed') {
    const bw = fresh ? 40 : 74;
    const b = el('g', { class: 'badge' + (fresh ? '' : ' removed'), transform: `translate(${rightEdge - bw},${top - 13})` }, g);
    el('rect', { width: bw, height: 18, rx: 9 }, b);
    text(b, bw / 2, 13, fresh ? 'NEW' : 'REMOVED', '', { 'text-anchor': 'middle' });
    rightEdge -= bw + 6;
  }
  text(g, 16, top, fitText(kind.toUpperCase(), 11, 400, rightEdge - 22), 'kind'); // measured wider to allow for letter spacing
  text(g, 16, top + 22, fitText(name, 15, 650, w - 32), 'name');
  const meta = n.type === 'external' ? kind : `${compact(n.data.stats.loc)} LOC`;
  text(g, 16, top + 2, fitText(meta, 15, 400, rightEdge - 22), 'compact-meta');
  text(g, 16, top + 28, tailText(name, 21, 650, w - 32), 'compact-name');
  text(g, w / 2, h / 2 + (isDb ? 14 : 6), tailText(name, 28, 650, w - 24), 'far-name', { 'text-anchor': 'middle', 'aria-hidden': 'true' });
  text(g, 16, top + 40, fitText(stats, 12, 400, w - 32), 'stats');

  if (n.type !== 'external' && !n.outside) {
    const by = h - 15;
    if (d.added || d.deleted) {
      const t = el('text', { x: 16, y: by + 4, class: 'delta' }, g);
      const plus = el('tspan', { class: 'plus' }, t); plus.textContent = '+' + compact(d.added);
      const minus = el('tspan', { class: 'minus', dx: 6 }, t); minus.textContent = '−' + compact(d.deleted);
      const tw = textWidth(`+${compact(d.added)} −${compact(d.deleted)}`, 12, 600) + 6;
      const mx = 16 + tw + 10, mw = w - 16 - mx;
      if (mw > 20) {
        el('rect', { x: mx, y: by - 2, width: mw, height: 4, rx: 2, class: 'track' }, g);
        if (d.added) {
          el('rect', { x: mx, y: by - 2, width: Math.max(4, mw * share), height: 4, rx: 2, class: 'meter' }, g);
          el('rect', { x: 16, y: h - 10, width: Math.max(4, (w - 32) * share), height: 4, rx: 2, class: 'compact-meter' }, g);
        }
      }
    } else if (state.model.git || state.comparisonSide) {
      text(g, 16, by + 4, state.comparisonSide ? 'Git version snapshot' : state.act.commits.length ? 'no changes in window' : 'no recent changes', 'quiet');
    }
  }
  if (isLive(n.key)) {
    el('circle', { cx: w - 6, cy: 6, r: 4.5, class: 'livering' }, g);
    el('circle', { cx: w - 6, cy: 6, r: 4.5, class: 'livedot' }, g);
  }
  g.addEventListener('click', (ev) => { ev.stopPropagation(); if (!state.dragged) select(n.key); });
  g.addEventListener('dblclick', (ev) => { ev.stopPropagation(); drill(n.key); });
  g.addEventListener('keydown', (ev) => {
    if (ev.key === 'Enter' || ev.key === ' ') { ev.preventDefault(); select(n.key); $('#panel').focus({ preventScroll: true }); }
  });
  g.addEventListener('mouseenter', (ev) => { highlight(n.key); showTip(ev, nodeTip(n, d)); });
  g.addEventListener('mousemove', moveTip);
  g.addEventListener('mouseleave', () => { highlight(null); hideTip(); });
}

function highlight(key) {
  const root = $('#map .view');
  state.hover = key;
  if (!root || state.focus || state.cycle || state.panelTab === 'files') return;
  root.querySelectorAll('.hl').forEach((x) => x.classList.remove('hl'));
  if (!key) { root.classList.remove('dimmed'); return; }
  root.classList.add('dimmed');
  root.querySelector(`.node[data-key="${CSS.escape(key)}"]`)?.classList.add('hl');
  root.querySelectorAll('.edge').forEach((e) => {
    if (e.dataset.from === key || e.dataset.to === key) {
      e.classList.add('hl');
      const other = e.dataset.from === key ? e.dataset.to : e.dataset.from;
      root.querySelector(`.node[data-key="${CSS.escape(other)}"]`)?.classList.add('hl');
    }
  });
}

function nodeTip(n, d) {
  if (n.type === 'external') return `<b>${esc(n.data.name)}</b><div class="m">${esc(n.data.libraries.join(', '))}</div>`;
  const s = n.data.stats;
  let h = `<b>${esc(n.data.name)}</b><div class="m">${fmt(s.loc)} LOC · ${fmt(s.files)} files</div>`;
  if (d.added || d.deleted) h += `<div><span class="good">+${fmt(d.added)}</span> <span class="bad">−${fmt(d.deleted)}</span> <span class="m">${WINDOW_LABEL[state.win]}${d.commits ? ' · ' + d.commits + ' commits' : ''}</span></div>`;
  if (isLive(n.key)) h += `<div class="livetxt">● uncommitted changes</div>`;
  if (n.type !== 'external' && !n.outside && state.level !== 'component') h += `<div class="m">double-click to open</div>`;
  return h;
}

function edgeTip(e) {
  const a = elementInfo(e.from), b = elementInfo(e.to);
  const what = state.idx.externals.has(e.to) ? 'calls' : 'depends on';
  return `<b>${esc(a?.name)}</b> ${what} <b>${esc(b?.name)}</b><div class="m">${e.weight} import${e.weight === 1 ? '' : 's'}${e.tests ? e.tests === e.weight ? ', only in tests' : `, ${e.tests} in tests` : ''}</div>` +
    (e.isNew ? `<div class="good">${state.comparisonSide ? 'Added between versions' : 'new ' + esc(WINDOW_LABEL[state.win])}</div>` : '') +
    (e.isRemoved ? '<div class="bad">Removed between versions</div>' : '');
}

function fileName(path, comp) {
  const prefix = comp.path + '/';
  return path.startsWith(prefix) ? path.slice(prefix.length) : path;
}

// Code level: the files of one component as a treemap sized by LOC.
function renderTreemap(root) {
  const comp = state.idx.components.get(state.scope);
  const canvas = $('#canvas');
  $('#map-summary').textContent = `${comp.files.length} file${comp.files.length === 1 ? '' : 's'} · sized by lines of code`;
  const W = 1000, H = Math.round(W * Math.min(0.9, Math.max(0.45, (canvas.clientHeight - 100) / Math.max(1, canvas.clientWidth - 80))));
  const files = [...comp.files].sort((a, b) => b.loc - a.loc);
  const rects = squarify(files.map((f) => ({ f, v: Math.max(1, f.loc) })), { x: 0, y: 0, w: W, h: H });
  const cont = state.idx.contOf.get(comp.id);
  const b = el('g', { class: 'boundary' }, root);
  el('rect', { x: -20, y: -46, width: W + 40, height: H + 66, rx: 16 }, b);
  const t = text(b, -4, -22, comp.name, 'bname');
  t.appendChild(Object.assign(document.createElementNS(NS, 'tspan'), { textContent: `  Component · ${LANG[comp.language] || comp.language} · in ${cont.name}` })).setAttribute('class', 'bkind');
  const maxAdded = Math.max(1, ...files.map((f) => deltaOf('file:' + f.path).added));
  for (const r of rects) {
    const f = r.item.f, key = 'file:' + f.path;
    const d = deltaOf(key);
    const cls = ['tile-file'];
    const change = versionChange(key);
    if (change) cls.push('version-' + change);
    const g = el('g', { class: cls.join(' '), transform: `translate(${r.x + 2},${r.y + 2})`, 'data-key': key, tabindex: 0, role: 'button', 'aria-label': `${f.path}, ${fmt(f.loc)} lines of code. Enter to inspect.` }, root);
    const w = Math.max(0, r.w - 4), h = Math.max(0, r.h - 4);
    el('rect', { width: w, height: h, rx: 8, class: 'bg' }, g);
    if (d.added) el('rect', { width: w, height: h, rx: 8, class: 'tint', fill: 'var(--heat)', 'fill-opacity': (0.05 + 0.2 * Math.sqrt(d.added / maxAdded)).toFixed(3), 'pointer-events': 'none' }, g);
    const name = fileName(f.path, comp);
    if (w > 56 && h > 30) {
      text(g, 10, 20, fitText(name, 12.5, 600, w - 20), 'fname');
      if (h > 46) {
        let meta = `${fmt(f.loc)} LOC`;
        if (d.added || d.deleted) meta += `  +${compact(d.added)} −${compact(d.deleted)}`;
        text(g, 10, 37, fitText(meta, 11, 400, w - 20), 'fmeta');
      }
      if (f.test && h > 62) text(g, 10, 53, 'test', 'ftest');
    }
    if (isLive(key)) {
      el('circle', { cx: w - 9, cy: 9, r: 4, class: 'livering', fill: 'none', stroke: 'var(--live)' }, g);
      el('circle', { cx: w - 9, cy: 9, r: 4, fill: 'var(--live)' }, g);
    }
    g.addEventListener('click', (ev) => { ev.stopPropagation(); if (!state.dragged) select(key); });
    g.addEventListener('keydown', (ev) => {
      if (ev.key === 'Enter' || ev.key === ' ') { ev.preventDefault(); select(key); $('#panel').focus({ preventScroll: true }); }
    });
    g.addEventListener('mouseenter', (ev) => showTip(ev, `<b>${esc(name)}</b><div class="m">${fmt(f.loc)} LOC${f.test ? ' · test' : ''}</div>${d.added || d.deleted ? `<div><span class="good">+${fmt(d.added)}</span> <span class="bad">−${fmt(d.deleted)}</span> <span class="m">${WINDOW_LABEL[state.win]}</span></div>` : ''}`));
    g.addEventListener('mousemove', moveTip);
    g.addEventListener('mouseleave', hideTip);
  }
  return { width: W, height: H, top: -46, key: files.map((f) => f.path).join(',') };
}

function squarify(items, rect) {
  const total = items.reduce((s, i) => s + i.v, 0) || 1;
  const scale = (rect.w * rect.h) / total;
  const nodes = items.map((i) => ({ item: i, area: i.v * scale }));
  const out = [];
  let { x, y, w, h } = rect;
  let row = [];
  const worst = (r, side) => {
    const s = r.reduce((a, n) => a + n.area, 0);
    const max = Math.max(...r.map((n) => n.area)), min = Math.min(...r.map((n) => n.area));
    return Math.max((side * side * max) / (s * s), (s * s) / (side * side * min));
  };
  const flush = () => {
    const s = row.reduce((a, n) => a + n.area, 0);
    if (w >= h) {
      const rw = s / h;
      let yy = y;
      for (const n of row) { const rh = n.area / rw; out.push({ item: n.item, x, y: yy, w: rw, h: rh }); yy += rh; }
      x += rw; w -= rw;
    } else {
      const rh = s / w;
      let xx = x;
      for (const n of row) { const rw = n.area / rh; out.push({ item: n.item, x: xx, y, w: rw, h: rh }); xx += rw; }
      y += rh; h -= rh;
    }
    row = [];
  };
  for (let i = 0; i < nodes.length;) {
    const side = Math.min(w, h);
    if (!row.length || worst([...row, nodes[i]], side) <= worst(row, side)) row.push(nodes[i++]);
    else flush();
  }
  if (row.length) flush();
  return out;
}

function renderLegend() {
  const lg = $('#legend');
  if (state.comparisonSide) {
    lg.innerHTML = '<span class="good">Green = added in To</span><span class="bad">Red = removed from From</span>' +
      (state.level === 'component' ? '<span>Blue = modified · tile size = LOC</span>' : '<span><i class="arrow"></i>depends on</span><span><i class="dash"></i>outside this scope</span>');
    return;
  }
  lg.innerHTML = (state.model.git ? `<span><i class="meter"></i>Lines added</span><span><i class="dot"></i>Uncommitted</span>` : '') +
    (state.level === 'component' ? '<span>tile size = lines of code</span>' : '<span><i class="arrow"></i>depends on</span>' +
      (state.act.baseline ? '<span><i class="arrow new"></i>new dependency</span>' : '') + '<span><i class="dash"></i>outside this scope</span>');
}

// ---------------------------------------------------------------- pan & zoom

function applyView() {
  const vp = $('#map .viewport');
  if (vp) vp.setAttribute('transform', `translate(${state.view.x.toFixed(1)},${state.view.y.toFixed(1)}) scale(${state.view.k.toFixed(4)})`);
  const zoom = state.view.k;
  $('#map').classList.toggle('compact', zoom >= 0.5 && zoom < 0.84);
  $('#map').classList.toggle('far', zoom < 0.5);
  $('#zoom-level').textContent = Math.round(state.view.k * 100) + '%';
}

function fit() {
  const c = $('#canvas');
  const s = state.size || { width: 100, height: 100, top: 0 };
  const cw = c.clientWidth, ch = c.clientHeight;
  const top = s.top || 0;
  const H = s.height - top, W = s.width + 60;
  const k = Math.max(0.01, Math.min((cw - 64) / W, (ch - 56) / H, 1.15));
  const y = 28 + (ch - 56 - H * k) / 2 - top * k;
  const x = (cw - s.width * k) / 2;
  state.view = { k, x, y };
  applyView();
}

function zoomAt(px, py, f) {
  const v = state.view;
  const k = Math.min(3, Math.max(0.15, v.k * f));
  v.x = px - (px - v.x) * (k / v.k);
  v.y = py - (py - v.y) * (k / v.k);
  v.k = k;
  applyView();
}

function setupPanZoom() {
  const svg = $('#map');
  // Scroll pans, pinch (ctrl+wheel) or cmd+wheel zooms — like design tools.
  svg.addEventListener('wheel', (e) => {
    e.preventDefault();
    if (e.ctrlKey || e.metaKey) {
      const r = svg.getBoundingClientRect();
      zoomAt(e.clientX - r.left, e.clientY - r.top, Math.exp(-e.deltaY * 0.01));
    } else {
      state.view.x -= e.deltaX;
      state.view.y -= e.deltaY;
      applyView();
    }
  }, { passive: false });
  let start = null;
  svg.addEventListener('pointerdown', (e) => {
    if (e.button !== 0) return;
    start = { x: e.clientX, y: e.clientY, vx: state.view.x, vy: state.view.y };
    state.dragged = false;
  });
  window.addEventListener('pointermove', (e) => {
    if (!start) return;
    const dx = e.clientX - start.x, dy = e.clientY - start.y;
    if (!state.dragged && Math.hypot(dx, dy) < 4) return;
    state.dragged = true;
    svg.classList.add('panning');
    state.view.x = start.vx + dx;
    state.view.y = start.vy + dy;
    applyView();
  });
  window.addEventListener('pointerup', () => {
    start = null;
    svg.classList.remove('panning');
    setTimeout(() => { state.dragged = false; }, 0);
  });
  window.addEventListener('pointercancel', () => { start = null; svg.classList.remove('panning'); });
  svg.addEventListener('click', () => { if (!state.dragged && (state.selected || state.focus || state.cycle)) clearSelection(); });
  $('#zoom-in').onclick = () => zoomAt(svg.clientWidth / 2, svg.clientHeight / 2, 1.25);
  $('#zoom-out').onclick = () => zoomAt(svg.clientWidth / 2, svg.clientHeight / 2, 0.8);
  $('#fit').onclick = fit;
  window.addEventListener('resize', () => { clearTimeout(state.rt); state.rt = setTimeout(() => { if (!state.model) return; renderChart(); renderMap(); fit(); }, 120); });
}

// ---------------------------------------------------------------- tooltip

function showTip(ev, html) { const t = $('#tip'); t.innerHTML = html; t.hidden = false; moveTip(ev); }
function moveTip(ev) {
  const t = $('#tip');
  const x = Math.min(ev.clientX + 14, window.innerWidth - t.offsetWidth - 8);
  const y = ev.clientY + 16 + t.offsetHeight > window.innerHeight ? ev.clientY - t.offsetHeight - 10 : ev.clientY + 16;
  t.style.left = x + 'px';
  t.style.top = y + 'px';
}
function hideTip() { $('#tip').hidden = true; }

// ---------------------------------------------------------------- navigation

function navigate(level, scope, { select: sel = null, push = true } = {}) {
  state.level = level;
  state.scope = scope;
  state.selected = sel;
  state.cycle = null;
  if (push) {
    const hash = level === 'system' ? '#/' : '#/' + encodeURIComponent(scope);
    if (location.hash !== hash) history.pushState(null, '', hash);
  }
  render();
  $('#panel').scrollTop = 0;
}

function drill(key) {
  const info = elementInfo(key);
  if (!info) return;
  if (info.type === 'container') navigate('container', key);
  else if (info.type === 'component') navigate('component', key);
  else select(key);
}

// select shows an element in the panel, moving the map to where it lives.
function select(key) {
  const info = elementInfo(key);
  if (!info) return;
  state.focus = null; state.cycle = null;
  state.panelTab = 'overview';
  if (info.type === 'container' && state.level !== 'system' && state.scope !== key) { navigate('system', null, { select: key }); return; }
  if (info.type === 'component' && state.level === 'system') { navigate('container', state.idx.contOf.get(key).id, { select: key }); return; }
  if (info.type === 'component' && state.level === 'component' && state.scope !== key) { navigate('container', state.idx.contOf.get(key).id, { select: key }); return; }
  if (info.type === 'component' && state.level === 'container' && state.idx.contOf.get(key).id !== state.scope) { navigate('container', state.idx.contOf.get(key).id, { select: key }); return; }
  if (info.type === 'file' && !(state.level === 'component' && state.scope === info.comp.id)) { navigate('component', info.comp.id, { select: key }); return; }
  state.selected = state.selected === key ? null : key;
  renderSelection();
}

function clearSelection() {
  state.selected = null; state.focus = null; state.cycle = null;
  renderSelection();
}

function fromHash() {
  let id;
  try { id = decodeURIComponent(location.hash.replace(/^#\/?/, '')); } catch { id = ''; }
  if (id && state.idx.containers.has(id)) return ['container', id];
  if (id && state.idx.components.has(id)) return ['component', id];
  if (!id && state.model.containers.length === 1) return ['container', state.model.containers[0].id];
  return ['system', null];
}

function renderCrumbs() {
  const nav = $('#crumbs');
  const parts = [['system', null, state.model.system.name, 'System']];
  if (state.level !== 'system') {
    const cont = state.level === 'container' ? state.idx.containers.get(state.scope) : state.idx.contOf.get(state.scope);
    parts.push(['container', cont.id, cont.name, 'Container']);
  }
  if (state.level === 'component') parts.push(['component', state.scope, state.idx.components.get(state.scope).name, 'Component']);
  nav.innerHTML = parts.map(([lvl, id, name, label], i) =>
    (i ? '<span class="sep">›</span>' : '') +
    `<button type="button" data-level="${lvl}" data-id="${esc(id ?? '')}" ${i === parts.length - 1 ? 'aria-current="true"' : ''}><span class="lvl">${label}</span>${esc(name)}</button>`).join('');
  nav.querySelectorAll('button').forEach((b) => { b.onclick = () => navigate(b.dataset.level, b.dataset.id || null); });
}

// ---------------------------------------------------------------- overview (tiles + chart)

function renderTiles() {
  const m = state.model, a = state.act, t = a.total;
  const comps = m.containers.reduce((s, c) => s + c.components.length, 0);
  const win = WINDOW_LABEL[state.win];
  const languages = Object.entries(m.totals.languages || {}).sort((a, b) => b[1] - a[1]);
  const tiles = [
    ['Lines of code', compact(m.totals.loc), m.git ? `${deltaHTML(t)} ${esc(win)}` : languages.map(([k]) => esc(LANG[k] || k)).join(' · ')],
    ['Components', fmt(comps), (() => {
      const ch = archChanges('system');
      if (ch && (ch.components.length || ch.added.length || ch.removed.length)) {
        return `<span class="good">+${ch.components.length} new</span> · deps <span class="good">+${ch.added.length}</span> <span class="bad">−${ch.removed.length}</span>`;
      }
      return `${m.containers.length} container${m.containers.length === 1 ? '' : 's'} · ${fmt(m.totals.files)} file${m.totals.files === 1 ? '' : 's'}`;
    })()],
  ];
  if (m.git) {
    tiles.push(state.win === 'now'
      ? ['Uncommitted files', fmt(a.liveFiles.size), a.liveFiles.size ? 'In your working tree' : 'No source changes']
      : ['Commits', fmt(t.commits), `${esc(win)} · ${fmt(t.newFiles)} new file${t.newFiles === 1 ? '' : 's'}`]);
    tiles.push(['Agent contribution', t.added ? pct(t.agentAdded, t.added) : '—', t.agentAdded ? [...a.agents.entries()].sort((x, y) => y[1] - x[1]).map(([n]) => esc(n)).join(', ') : (t.added ? 'No detected agent authors' : 'No added lines in period')]);
  } else {
    tiles.push(['Test code', pct(m.totals.testLoc, m.totals.loc), `${fmt(m.totals.testLoc)} LOC in tests`]);
    tiles.push(['Dependencies', fmt(m.relations.length), `${fmt(m.externals.length)} external system${m.externals.length === 1 ? '' : 's'}`]);
  }
  $('#tiles').innerHTML = tiles.map(([l, v, s]) => `<div class="tile"><div class="label">${l}</div><div class="value">${v}</div><div class="sub">${s}</div></div>`).join('');
}

function dailySeries() {
  const m = state.model;
  if (!m.git) return [];
  const start = new Date(state.win === 'now' ? now() : Math.max(Date.parse(m.git.since), state.act.since)); start.setHours(0, 0, 0, 0);
  const today = new Date(now()); today.setHours(0, 0, 0, 0);
  const days = [];
  const byDay = new Map();
  for (let d = new Date(start); d <= today; d.setDate(d.getDate() + 1)) {
    const row = { date: new Date(d), added: 0, deleted: 0, commits: 0, agent: 0 };
    days.push(row);
    byDay.set(row.date.toDateString(), row);
  }
  for (const c of state.act.commits) {
    const row = byDay.get(new Date(c.worktree ? now() : c.time).toDateString());
    if (!row) continue;
    if (!c.worktree) row.commits++;
    for (const ch of c.changes) { row.added += ch.added; row.deleted += ch.deleted; if (c.agent) row.agent += ch.added; }
  }
  return days;
}

function bar(x, y, w, h, up) {
  const r = Math.min(4, w / 2, h);
  if (h <= 0) return '';
  return up
    ? `M${x},${y + h} V${y + r} Q${x},${y} ${x + r},${y} H${x + w - r} Q${x + w},${y} ${x + w},${y + r} V${y + h} Z`
    : `M${x},${y} V${y + h - r} Q${x},${y + h} ${x + r},${y + h} H${x + w - r} Q${x + w},${y + h} ${x + w},${y + h - r} V${y} Z`;
}

function renderChart() {
  const svg = $('#chart');
  if (!state.model) return;
  const days = dailySeries();
  svg.innerHTML = '';
  const W = svg.clientWidth || 480, H = svg.clientHeight || 92;
  svg.setAttribute('viewBox', `0 0 ${W} ${H}`);
  svg.setAttribute('aria-label', `Daily lines added and deleted, ${WINDOW_LABEL[state.win]}`);
  if (!days.length) { text(svg, 4, H / 2, 'No git history available', 'tick'); return; }
  if (!days.some((d) => d.added || d.deleted)) {
    text(svg, 4, H / 2, 'No line changes in this period', 'tick');
    return;
  }
  const padL = 34, padR = 4, padT = 6, padB = 16;
  const maxUp = Math.max(1, ...days.map((d) => d.added));
  const maxDown = Math.max(...days.map((d) => d.deleted));
  const plotH = H - padT - padB;
  const downShare = maxDown ? Math.max(0.2, Math.min(0.45, maxDown / (maxUp + maxDown))) : 0;
  const base = padT + plotH * (1 - downShare);
  const upH = base - padT, downH = plotH * downShare;
  const band = (W - padL - padR) / days.length;
  const bw = Math.max(1.5, Math.min(24, band * 0.72));
  const xOf = (i) => padL + i * band + (band - bw) / 2;
  el('line', { x1: padL, x2: W - padR, y1: padT, y2: padT, class: 'grid' }, svg);
  text(svg, padL - 6, padT + 4, '+' + compact(maxUp), 'tick', { 'text-anchor': 'end' });
  if (maxDown) text(svg, padL - 6, base + downH, '−' + compact(maxDown), 'tick', { 'text-anchor': 'end' });
  days.forEach((d, i) => {
    const x = xOf(i);
    if (d.added) el('path', { d: bar(x, base - (d.added / maxUp) * upH, bw, (d.added / maxUp) * upH - 1, true), class: 'add' }, svg);
    if (d.deleted && maxDown) el('path', { d: bar(x, base + 1, bw, (d.deleted / maxDown) * downH - 1, false), class: 'del' }, svg);
  });
  el('line', { x1: padL, x2: W - padR, y1: base, y2: base, class: 'base' }, svg);
  const label = (d) => d.date.toLocaleDateString('en-US', { month: 'short', day: 'numeric' });
  if (days.length > 1) text(svg, padL, H - 3, label(days[0]), 'tick');
  text(svg, W - padR, H - 3, 'today', 'tick', { 'text-anchor': 'end' });
  if (days.length > 20) text(svg, padL + (W - padL - padR) / 2, H - 3, label(days[Math.floor(days.length / 2)]), 'tick', { 'text-anchor': 'middle' });
  days.forEach((d, i) => {
    const hit = el('rect', { x: padL + i * band, y: padT, width: band, height: plotH, class: 'hit' }, svg);
    const tip = `<b>${label(d)}</b><div><span class="good">+${fmt(d.added)}</span> <span class="bad">−${fmt(d.deleted)}</span> <span class="m">${d.commits} commit${d.commits === 1 ? '' : 's'}</span></div>` +
      (d.added ? `<div class="m">${pct(d.agent, d.added)} by agents</div>` : '');
    hit.addEventListener('mouseenter', (ev) => showTip(ev, tip));
    hit.addEventListener('mousemove', moveTip);
    hit.addEventListener('mouseleave', hideTip);
  });
}

// ---------------------------------------------------------------- panel

function deltaHTML(d) {
  return `<span class="good">+${fmt(d.added)}</span> <span class="bad">−${fmt(d.deleted)}</span>`;
}

function fileRows(files, limit = files.length) {
  const max = files.reduce((v, f) => Math.max(v, f.added + f.deleted), 1);
  return '<ul class="rows file-rows">' + files.slice(0, limit).map((f) => {
    const split = f.path.lastIndexOf('/') + 1;
    const exists = state.idx.files.has(f.path);
    const status = !exists ? 'Off map' : f.new || f.newFiles ? 'New' : '';
    const local = !state.focus && state.win !== 'now' && state.act.liveFiles.has(f.path);
    const content = `<span class="t wrap">${esc(f.path.slice(split))}</span><span class="n">${deltaHTML(f)}</span>` +
      `<span class="m">${esc(f.path.slice(0, split) || './')}</span><span class="n m">${local ? '<span class="livetxt">● Uncommitted</span> ' : ''}${status}</span>` +
      `<span class="bar"><i style="width:${100 * f.added / max}%"></i><i style="width:${100 * f.deleted / max}%"></i></span>`;
    return exists
      ? `<li><button type="button" class="row" data-select="file:${esc(f.path)}" title="${esc(f.path)}">${content}</button></li>`
      : `<li class="row" title="${esc(f.path)} is no longer on the map">${content}</li>`;
  }).join('') + '</ul>';
}

// A file sits in the context of its component. At the top of a single-container
// project also include paths whose components disappeared from the map.
function fileScope() {
  const { idx, selected, level, scope } = state;
  if (idx.containers.has(selected) || idx.components.has(selected)) return selected;
  if (level === 'component' || (level === 'container' && idx.containers.size > 1)) return scope;
  return 'system';
}

function fileResults() {
  const files = state.focus ? state.act.commits.find((c) => c.hash === state.focus).changes : changedFiles(fileScope(), state.fileQuery);
  if (!state.focus) state.reviewKeys = touchedKeys(files);
  if (!files.length) return '<p class="note" role="status">' + (state.fileQuery.trim() ? 'No matching files.' :
    state.win === 'now' ? 'No uncommitted source changes here.' : 'No source changes here in this period.') + '</p>';
  const remaining = files.length - state.fileLimit;
  const count = `${fmt(files.length)} file${files.length === 1 ? '' : 's'}`;
  return (state.focus ? '' : `<p class="file-count" role="status">${count} · most lines changed first</p>`) +
    fileRows(files, state.fileLimit) +
    (remaining > 0 ? `<button type="button" class="btn" data-more-files>Show more (${fmt(remaining)} remaining)</button>` : '');
}

function commitRows(commits, key, limit = 40) {
  if (!commits.length) return `<p class="note">No changes ${esc(WINDOW_LABEL[state.win])}.</p>`;
  return '<ul class="rows">' + commits.slice(0, limit).map((c) => {
    const changes = c.changes.filter((ch) => changeMatches(ch, key));
    const d = changes.reduce((s, ch) => ({ added: s.added + ch.added, deleted: s.deleted + ch.deleted }), { added: 0, deleted: 0 });
    const who = c.worktree ? '<span class="chip wt">working tree</span>' : `${esc(c.author)}${c.agent ? `<span class="chip agent">${esc(c.agent)}</span>` : ''}`;
    return `<li><button type="button" data-commit="${esc(c.hash)}" class="row" title="${esc(c.subject)}"><span class="t">${esc(c.subject)}</span><span class="n">${deltaHTML(d)}</span><span class="m">${who} · ${ago(c.time)}</span><span class="n m">${changes.length} file${changes.length === 1 ? '' : 's'}</span></button></li>`;
  }).join('') + '</ul>' + (commits.length > limit ? `<p class="note">and ${commits.length - limit} more</p>` : '');
}

function barRows(rows) {
  const max = Math.max(1, ...rows.map((r) => r.value));
  return '<ul class="rows">' + rows.map((r) => `<li><button type="button" class="row" data-select="${esc(r.key)}" title="${esc(r.name)}"><span class="t">${esc(r.name)}</span><span class="n">${r.right}</span>${r.meta ? `<span class="m">${r.meta}</span><span></span>` : ''}<span class="bar"><i style="width:${Math.max(2, (100 * r.value) / max).toFixed(1)}%"></i></span></button></li>`).join('') + '</ul>';
}

// authorship sums the lines added to an element by who wrote them.
function authorship(commits, key) {
  const by = new Map();
  for (const c of commits) {
    const who = c.agent || (c.worktree ? 'Uncommitted' : 'No agent detected');
    for (const ch of c.changes) if (ch.added && changeMatches(ch, key)) by.set(who, (by.get(who) || 0) + ch.added);
  }
  return [...by].sort((a, b) => b[1] - a[1]);
}

function authorRows(commits, key) {
  const rows = authorship(commits, key), total = rows.reduce((s, [, n]) => s + n, 0);
  if (!total) return '';
  return '<h3>Lines added by</h3><ul class="rows">' + rows.map(([who, n]) =>
    `<li class="row"><span class="t">${esc(who)}</span><span class="n">${pct(n, total)} · +${fmt(n)}</span><span class="bar"><i style="width:${((100 * n) / total).toFixed(1)}%"></i></span></li>`).join('') + '</ul>';
}

function cycleRows() {
  const cycles = state.graph?.cycles || [];
  if (!cycles.length) return '';
  return '<h3>Dependency cycles</h3><p class="note">Each group depends on itself in a loop, so a change can reach all of it. Select one to see it on the map.</p><ul class="rows">' + cycles.map((keys, i) => {
    const names = keys.map((k) => elementInfo(k)?.name || k);
    return `<li><button type="button" class="row ${state.cycle === keys ? 'on' : ''}" data-cycle="${i}"><span class="t wrap">${names.length === 2 ? `${esc(names[0])} ⇄ ${esc(names[1])}` : esc(names.join(', '))}</span><span class="n m">${keys.length} elements</span></button></li>`;
  }).join('') + '</ul>';
}

function relationsOf(key) {
  const { model, idx } = state;
  const matchFrom = (id) => id === key || (idx.containers.has(key) && idx.contOf.get(id)?.id === key);
  const uses = new Map(), usedBy = new Map();
  for (const r of model.relations) {
    const toCont = idx.contOf.get(r.to)?.id || (idx.containers.has(r.to) ? r.to : null);
    const toMatches = r.to === key || (idx.containers.has(key) && toCont === key);
    if (matchFrom(r.from) && !toMatches) {
      const t = idx.containers.has(key) ? (idx.externals.has(r.to) ? r.to : toCont) : r.to;
      uses.set(t, (uses.get(t) || 0) + r.weight);
    }
    if (toMatches && !matchFrom(r.from)) {
      const f = idx.containers.has(key) ? idx.contOf.get(r.from).id : r.from;
      usedBy.set(f, (usedBy.get(f) || 0) + r.weight);
    }
  }
  const list = (m) => [...m.entries()].filter(([k]) => k && k !== key).map(([k, w]) => ({ key: k, name: elementInfo(k)?.name || k, w })).sort((a, b) => b.w - a.w);
  return { uses: list(uses), usedBy: list(usedBy) };
}

function linkRows(list) {
  if (!list.length) return '<p class="note">None</p>';
  return '<ul class="rows">' + list.map((x) => `<li><button type="button" class="row" data-select="${esc(x.key)}" title="${esc(x.name)}"><span class="t">${esc(x.name)}</span><span class="n m">${x.w} import${x.w === 1 ? '' : 's'}</span></button></li>`).join('') + '</ul>';
}

function renderPanel() {
  const p = $('#panel');
  $('#clear-selection').hidden = !state.selected && !state.focus && !state.cycle;
  const scope = fileScope(), count = deltaOf(scope).changedFiles;
  $('#file-total').textContent = fmt(count);
  document.querySelectorAll('[data-tab]').forEach((b) => {
    b.setAttribute('aria-selected', String(b.dataset.tab === state.panelTab));
    b.tabIndex = b.dataset.tab === state.panelTab ? 0 : -1;
  });
  p.setAttribute('aria-labelledby', 'tab-' + state.panelTab);
  if (state.panelTab !== 'files') state.reviewKeys = null;
  if (state.focus) { p.innerHTML = panelCommit(); return; }
  if (state.panelTab === 'files') {
    const active = document.activeElement;
    const caret = active?.id === 'file-filter' && [active.selectionStart, active.selectionEnd];
    p.innerHTML = `<div class="kicker">Changed files · ${WINDOW_LABEL[state.win]}</div><h2>${esc(elementInfo(scope).name)}</h2>` +
      (count || state.fileQuery || caret ? `<input type="search" id="file-filter" placeholder="Filter by path…" aria-label="Filter changed files by path" aria-controls="file-results" value="${esc(state.fileQuery)}" autocomplete="off" spellcheck="false">` : '') +
      `<div id="file-results">${fileResults()}</div>`;
    if (caret) {
      $('#file-filter').focus({ preventScroll: true });
      $('#file-filter').setSelectionRange(...caret);
    }
    return;
  }
  const key = state.selected || (state.level === 'system' ? 'system' : state.scope);
  p.innerHTML = panelElement(key, !state.selected);
}

// archChanges lists the structural differences between the start of the
// window and now that involve an element.
function archChanges(key) {
  const b = state.act.baseline;
  if (!b) return null;
  const { idx, model } = state;
  const owns = (id) => key === 'system' || id === key || idx.contOf.get(id)?.id === key;
  const product = (r) => !idx.components.get(r.from)?.role;
  const index = (rels) => new Map(rels.filter(product).map((r) => [r.from + '\u0000' + r.to, r]));
  const cur = index(model.relations), old = index(b.relations);
  const touches = (r) => owns(r.from) || owns(r.to);
  const comps = key === 'system' ? [...idx.components.values()]
    : idx.containers.has(key) ? idx.containers.get(key).components
    : idx.components.has(key) ? [idx.components.get(key)] : [];
  return {
    components: comps.filter((c) => isNew(c.id)),
    added: [...cur.entries()].filter(([k, r]) => !old.has(k) && touches(r)).map(([, r]) => r),
    removed: [...old.entries()].filter(([k, r]) => !cur.has(k) && touches(r)).map(([, r]) => r),
    externals: model.externals.filter((e) => isNew(e.id) && [...cur.values()].some((r) => r.to === e.id && owns(r.from))),
  };
}

function shortName(id, scopeKey) {
  const info = elementInfo(id);
  if (!info) return id.replace(/^ext:/, '');
  const cont = state.idx.contOf.get(id);
  if (!cont || cont.id === scopeKey || state.idx.contOf.get(scopeKey)?.id === cont.id) return info.name;
  return `${cont.name} · ${info.name}`;
}

function archHTML(key) {
  const win = WINDOW_LABEL[state.win];
  if (state.act.youngRepo) return `<h3>Architecture · ${esc(win)}</h3><p class="note">The repository is younger than this window, so everything is new.</p>`;
  const ch = archChanges(key);
  if (!ch) return '';
  const rows = [
    ...ch.components.map((c) => ({ sel: c.id, sign: '+', text: shortName(c.id, key), what: 'new component' })),
    ...ch.externals.map((e) => ({ sel: e.id, sign: '+', text: e.name, what: 'new external system' })),
    ...ch.added.map((r) => ({ sel: r.from, sign: '+', text: `${shortName(r.from, key)} → ${shortName(r.to, key)}`, what: 'new dependency' })),
    ...ch.removed.map((r) => ({ sel: r.from, sign: '−', text: `${shortName(r.from, key)} → ${shortName(r.to, key)}`, what: 'dependency removed' })),
  ];
  let h = `<h3>Architecture · ${esc(win)}</h3>`;
  if (!rows.length) return h + `<p class="note">No structural changes since ${esc(state.act.baseline.rev)}.</p>`;
  const limit = 14;
  h += '<ul class="rows">' + rows.slice(0, limit).map((r) =>
    `<li><button type="button" class="row" data-select="${esc(r.sel)}"><span class="t wrap"><b class="${r.sign === '+' ? 'good' : 'bad'}">${r.sign}</b> ${esc(r.text)}</span><span></span><span class="m">${r.what}</span></button></li>`).join('') + '</ul>';
  if (rows.length > limit) h += `<p class="note">and ${rows.length - limit} more</p>`;
  return h;
}

function panelElement(key, isScope) {
  const info = elementInfo(key);
  if (!info) return '';
  const { idx } = state;
  const d = info.type === 'external' ? null : deltaOf(key);
  const win = WINDOW_LABEL[state.win];
  let h = '';
  const kicker = { system: 'Software system', container: 'Container', component: 'Component', file: 'File', external: 'External system' }[info.type];
  h += `<div class="kicker">${kicker}${isScope ? ' · current view' : ''}</div><h2>${esc(info.name)}</h2>`;
  if (info.type === 'container') h += `<div class="tech">${esc(info.data.technology)}</div><div class="path">${esc(info.data.path || './')}</div>`;
  if (info.type === 'component') h += `<div class="tech">${esc(LANG[info.data.language] || info.data.language)} · in ${esc(idx.contOf.get(key).name)}</div><div class="path">${esc(info.data.path || './')}</div>`;
  if (info.type === 'file') h += `<div class="path">${esc(info.data.path)}</div>`;
  if (info.type === 'external') h += `<div class="tech">${esc(info.data.kind)}</div>`;

  if (info.type === 'external') {
    if (state.panelTab === 'activity') return h + '<p class="note">External systems have no local files or commit history. Select a component to explore its activity.</p>';
    const users = state.model.relations.filter((r) => r.to === key).map((r) => ({ key: r.from, name: elementInfo(r.from)?.name + ' · ' + idx.contOf.get(r.from)?.name, w: r.weight }));
    h += `<h3>Detected through</h3><div class="tags">${info.data.libraries.map((l) => `<span>${esc(l)}</span>`).join('')}</div>`;
    h += `<h3>Used by</h3>${linkRows(users)}`;
    return h;
  }

  const loc = info.type === 'file' ? info.data.loc : info.stats.loc;
  const files = info.type === 'file' ? 1 : info.stats.files;
  const fileThird = state.comparisonSide ? esc(versionChange(key) || 'unchanged') : fmt(d.commits);
  h += `<div class="facts"><div class="fact"><b>${compact(loc)}</b><span>lines of code</span></div>` +
    (info.type === 'file' ? `<div class="fact"><b>${info.data.test ? 'yes' : 'no'}</b><span>test file</span></div>` : `<div class="fact"><b>${fmt(files)}</b><span>files</span></div>`) +
    `<div class="fact"><b>${info.type === 'file' ? fileThird : pct(info.stats.testLoc, info.stats.loc)}</b><span>${info.type === 'file' ? state.comparisonSide ? 'between versions' : 'commits' : 'test code'}</span></div></div>`;
  if (state.comparisonSide) h += versionFacts(key);

  if (!isScope && (info.type === 'container' || info.type === 'component')) {
    h += `<div class="actions"><button type="button" class="btn primary" data-open="${esc(key)}">Open ${info.type === 'container' ? 'components' : 'files'} ›</button></div>`;
  }

  if (state.model.git) {
    const commits = () => state.act.commits.filter((c) => c.changes.some((ch) => changeMatches(ch, key)));
    const agentShare = d.agentAdded ? ` · ${pct(d.agentAdded, d.added)} by agents` : '';
    h += `<h3>Changes · ${esc(win)}</h3><p class="lede" style="margin:0 0 6px">${deltaHTML(d)} lines · ${fmt(d.commits)} commit${d.commits === 1 ? '' : 's'}${d.newFiles ? ` · ${fmt(d.newFiles)} new file${d.newFiles === 1 ? '' : 's'}` : ''}${agentShare}</p>`;
    if (state.panelTab === 'activity') {
      const recent = commits();
      h += authorRows(recent, key) + `<h3>${info.type === 'file' ? 'Commits' : 'Recent commits'}</h3>` + commitRows(recent, key);
      if (info.type !== 'file') h += archHTML(key);
      return h;
    }
    if (info.type === 'system' || info.type === 'container') {
      const comps = info.type === 'system' ? [...idx.components.values()] : info.data.components;
      const hot = comps.map((c) => ({ c, d: deltaOf(c.id) })).filter((x) => x.d.added + x.d.deleted > 0).sort((a, b) => b.d.added + b.d.deleted - (a.d.added + a.d.deleted)).slice(0, 5);
      if (hot.length) {
        h += `<h3>Most active components</h3>` + barRows(hot.map(({ c, d: cd }) => ({
          key: c.id, name: c.name, value: cd.added + cd.deleted, right: deltaHTML(cd),
          meta: info.type === 'system' ? esc(idx.contOf.get(c.id).name) + (isLive(c.id) ? ' · <span class="livetxt">● uncommitted</span>' : '') : (isLive(c.id) ? '<span class="livetxt">● uncommitted</span>' : ''),
        })));
      }
    }
    if (info.type === 'file') h += `<h3>Recent commits</h3>` + commitRows(commits(), key, 5);
  }
  if (state.panelTab === 'activity') return h + '<p class="note">No git history available for this repository.</p>';

  if (isScope && state.level !== 'component') h += cycleRows();
  if (info.type === 'system' && state.model.containers.length) {
    h += `<h3>Containers</h3>` + barRows(state.model.containers.map((c) => ({ key: c.id, name: c.name, value: c.stats.loc, right: compact(c.stats.loc) + ' LOC', meta: esc(c.technology) })));
  }
  if (info.type === 'container') {
    h += `<details><summary>Components (${info.data.components.length})</summary>` + barRows([...info.data.components].sort((a, b) => b.stats.loc - a.stats.loc).map((c) => ({ key: c.id, name: c.name, value: c.stats.loc, right: compact(c.stats.loc) + ' LOC' }))) + '</details>';
  }
  if (info.type === 'component') {
    const fl = [...info.data.files].sort((a, b) => b.loc - a.loc).slice(0, 15);
    h += `<h3>Largest files</h3>` + barRows(fl.map((f) => ({ key: 'file:' + f.path, name: fileName(f.path, info.data), value: f.loc, right: fmt(f.loc) })));
  }
  if (info.type === 'container' || info.type === 'component') {
    const rel = relationsOf(key);
    if (rel.uses.length || rel.usedBy.length) {
      if (rel.uses.length) h += `<h3>Depends on</h3>${linkRows(rel.uses)}`;
      if (rel.usedBy.length) h += `<h3>Used by</h3>${linkRows(rel.usedBy)}`;
    } else if (info.type === 'component') h += '<h3>Dependencies</h3><p class="note">No dependencies detected in this repository.</p>';
  }
  if (info.type === 'container' && info.data.dependencies.length) {
    h += `<h3>Libraries</h3><div class="tags">${info.data.dependencies.slice(0, 40).map((l) => `<span>${esc(l)}</span>`).join('')}</div>`;
  }
  return h;
}

function panelCommit() {
  const c = state.act.commits.find((x) => x.hash === state.focus);
  if (!c) return '';
  const d = blank(), comps = new Map();
  for (const ch of c.changes) {
    d.added += ch.added; d.deleted += ch.deleted;
    if (!ch.component) continue;
    const cd = comps.get(ch.component) || blank();
    cd.added += ch.added; cd.deleted += ch.deleted;
    comps.set(ch.component, cd);
  }
  let h = `<div class="kicker">${c.worktree ? 'Uncommitted changes' : 'Commit ' + esc(c.hash.slice(0, 7))}</div><h2>${esc(c.subject)}</h2>`;
  h += `<div class="tech">${c.worktree ? 'working tree' : esc(c.author)}${c.agent ? `<span class="chip agent">${esc(c.agent)}</span>` : ''} · ${ago(c.time)}</div>`;
  h += `<p class="lede">${deltaHTML(d)} lines in ${c.changes.length} file${c.changes.length === 1 ? '' : 's'} across ${comps.size} component${comps.size === 1 ? '' : 's'}. Touched elements are outlined on the map.</p>`;
  h += `<div class="actions"><button type="button" class="btn" data-clear>Clear highlight</button></div>`;
  if (comps.size) h += `<h3>Components</h3>` + barRows([...comps].map(([id, cd]) => {
    return { key: id, name: elementInfo(id)?.name || id, value: cd.added + cd.deleted, right: deltaHTML(cd), meta: esc(state.idx.contOf.get(id)?.name || '') };
  }).sort((a, b) => b.value - a.value));
  h += `<h3>Files</h3><div id="file-results">${fileResults()}</div>`;
  return h;
}

function setupPanel() {
  const tabs = [...document.querySelectorAll('[data-tab]')];
  tabs.forEach((b, i) => {
    b.onclick = () => {
      state.panelTab = b.dataset.tab;
      state.focus = null; state.cycle = null;
      state.fileQuery = ''; state.fileLimit = FILE_PAGE;
      renderSelection();
    };
    b.onkeydown = (e) => {
      if (!['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(e.key)) return;
      e.preventDefault();
      const next = e.key === 'Home' ? 0 : e.key === 'End' ? tabs.length - 1 : (i + (e.key === 'ArrowRight' ? 1 : -1) + tabs.length) % tabs.length;
      tabs[next].click();
      tabs[next].focus();
    };
  });
  $('#clear-selection').onclick = clearSelection;
  $('#panel').addEventListener('input', (e) => {
    if (e.target.id !== 'file-filter') return;
    state.fileQuery = e.target.value; state.fileLimit = FILE_PAGE;
    $('#file-results').innerHTML = fileResults();
    syncMap();
  });
  $('#panel').addEventListener('click', (e) => {
    if (e.target.closest('[data-more-files]')) {
      const shown = state.fileLimit;
      state.fileLimit += FILE_PAGE;
      $('#file-results').innerHTML = fileResults();
      const first = $('#file-results').querySelectorAll('li')[shown];
      if (first) { first.tabIndex = -1; (first.querySelector('button') || first).focus(); }
      return;
    }
    const t = e.target.closest('[data-select],[data-open],[data-commit],[data-cycle],[data-clear]');
    if (!t) return;
    if (t.dataset.open) drill(t.dataset.open);
    else if (t.dataset.commit) { state.panelTab = 'activity'; state.fileLimit = FILE_PAGE; state.focus = t.dataset.commit; state.cycle = null; renderSelection(); }
    else if (t.dataset.cycle) { const c = state.graph.cycles[t.dataset.cycle]; state.cycle = state.cycle === c ? null : c; renderSelection(); }
    else if (t.hasAttribute('data-clear')) { state.focus = null; renderSelection(); }
    else if (t.dataset.select) { state.focus = null; const k = t.dataset.select; state.selected = null; select(k); }
    if (e.detail === 0) $('#panel').focus({ preventScroll: true });
  });
}

// ---------------------------------------------------------------- local project search

function searchElements(query) {
  if (!state.idx) return [];
  const q = query.trim().toLowerCase();
  const rows = [];
  const add = (key, name, path, type) => {
    const label = name.toLowerCase(), location = (path || '').toLowerCase();
    const tail = label.split('/').pop();
    if (q && !label.includes(q) && !location.includes(q)) return;
    const score = label === q || tail === q ? 0 : tail.startsWith(q) ? 1 : label.includes(q) ? 2 : 3;
    rows.push({ key, name, path: path || '', type, score });
  };
  for (const c of state.idx.containers.values()) add(c.id, c.name, c.path, 'container');
  for (const c of state.idx.components.values()) add(c.id, c.name, c.path, 'component');
  for (const e of state.idx.externals.values()) add(e.id, e.name, '', 'external');
  if (q) for (const [path] of state.idx.files) add('file:' + path, path.split('/').pop(), path, 'file');
  return rows.sort((a, b) => a.score - b.score || Number(a.type === 'file') - Number(b.type === 'file') || a.name.localeCompare(b.name)).slice(0, 30);
}

function setupSearch() {
  const dialog = $('#search-dialog'), input = $('#search-input'), results = $('#search-results');
  const update = () => {
    const rows = searchElements(input.value);
    $('#search-count').textContent = input.value.trim() ? `${rows.length === 30 ? 'First 30' : rows.length} result${rows.length === 1 ? '' : 's'}` : 'Browse your project';
    results.innerHTML = rows.length ? rows.map((r) => `<button type="button" class="search-result" data-result="${esc(r.key)}"><span><strong>${esc(r.name)}</strong>${r.path && r.path !== r.name ? `<small>${esc(r.path)}</small>` : ''}</span><span class="result-type">${r.type}</span></button>`).join('') : '<p class="search-empty">No matches. Try a file name or a shorter search.</p>';
  };
  const open = () => { if (!state.model) return; input.value = ''; update(); dialog.showModal(); input.focus(); };
  $('#search-open').onclick = open;
  $('#search-close').onclick = () => dialog.close();
  input.addEventListener('input', update);
  dialog.addEventListener('click', (e) => {
    const result = e.target.closest('[data-result]');
    if (result) { dialog.close(); select(result.dataset.result); $('#panel').focus(); }
    else if (e.target === dialog) {
      const rect = dialog.getBoundingClientRect();
      if (e.clientX < rect.left || e.clientX > rect.right || e.clientY < rect.top || e.clientY > rect.bottom) dialog.close();
    }
  });
  dialog.addEventListener('keydown', (e) => {
    const buttons = [...results.querySelectorAll('button')];
    if (e.key === 'Enter' && e.target === input) { e.preventDefault(); buttons[0]?.click(); }
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault();
      const index = buttons.indexOf(document.activeElement);
      const next = index + (e.key === 'ArrowDown' ? 1 : -1);
      if (next < 0) input.focus(); else buttons[Math.min(next, buttons.length - 1)]?.focus();
    }
  });
  window.addEventListener('keydown', (e) => {
    const typing = e.target.closest('input, textarea, [contenteditable="true"]');
    if ((e.key === '/' && !typing) || ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k')) { e.preventDefault(); if (!dialog.open) open(); }
  });
}

// ---------------------------------------------------------------- Git version comparison

// Paths identify architecture across versions: a manifest rename can change
// generated IDs without adding or removing the container or its components.
function versionIndex(m) {
  const idx = buildIndex(m), ids = new Map(), elements = new Map();
  const add = (id, canonical, name, type, data) => {
    ids.set(id, canonical); elements.set(canonical, { key: id, canonical, name, type, data });
  };
  for (const c of m.containers) {
    add(c.id, 'container:' + c.path, c.name, 'container', c);
    for (const comp of c.components) add(comp.id, 'component:' + JSON.stringify([c.path, comp.path]), comp.path || './', 'component', comp);
  }
  for (const e of m.externals) add(e.id, 'external:' + e.id, e.name, 'external', e);
  const dependencies = new Map(), libraries = new Map();
  for (const r of m.relations) {
    const from = ids.get(r.from), to = ids.get(r.to);
    if (!from || !to) continue;
    const canonical = JSON.stringify([from, to]);
    dependencies.set(canonical, { canonical, key: r.from, name: `${elements.get(from).name} → ${elements.get(to).name}`, value: r.weight, unit: 'imports' });
  }
  for (const c of m.containers) for (const lib of c.dependencies) {
    const canonical = JSON.stringify([c.path, lib]);
    libraries.set(canonical, { canonical, key: c.id, name: lib, scope: c.path || './' });
  }
  return { ...idx, ids, elements, dependencies, libraries };
}

function compareVersions(c) {
  const from = versionIndex(c.from.model), to = versionIndex(c.to.model);
  const changedPaths = new Set(c.files.map((f) => f.path));
  const changedElement = (a, b) => a.data.name !== b.data.name || a.data.technology !== b.data.technology ||
    ['loc', 'files', 'testLoc'].some((k) => a.data.stats?.[k] !== b.data.stats?.[k]) ||
    (b.type === 'component' && b.data.files.some((f) => changedPaths.has(f.path))) ||
    (b.type === 'container' && b.data.components.some((comp) => comp.files.some((f) => changedPaths.has(f.path))));
  const changes = (before, after, changed) => {
    const rows = [];
    for (const [key, b] of after) {
      const a = before.get(key);
      if (a && !changed(a, b)) continue;
      rows.push({ ...b, status: a ? 'modified' : 'added', side: 'to', before: a?.data?.stats?.loc ?? a?.value ?? 0, after: b.data?.stats?.loc ?? b.value ?? 0, unit: b.unit || (b.data?.stats ? 'LOC' : '') });
    }
    for (const [key, a] of before) if (!after.has(key)) rows.push({ ...a, status: 'removed', side: 'from', before: a.data?.stats?.loc ?? a.value ?? 0, after: 0, unit: a.unit || (a.data?.stats ? 'LOC' : '') });
    return rows.sort((a, b) => a.name.localeCompare(b.name));
  };
  const elements = (index, type) => new Map([...index.elements].filter(([, e]) => e.type === type));
  const diff = {
    indexes: { from, to },
    containers: changes(elements(from, 'container'), elements(to, 'container'), changedElement),
    components: changes(elements(from, 'component'), elements(to, 'component'), changedElement),
    externals: changes(elements(from, 'external'), elements(to, 'external'), (a, b) => a.data.name !== b.data.name || a.data.libraries.join('\0') !== b.data.libraries.join('\0')),
    dependencies: changes(from.dependencies, to.dependencies, (a, b) => a.value !== b.value),
    libraries: changes(from.libraries, to.libraries, () => false),
    files: c.files.map((f) => ({ name: f.path, key: 'file:' + f.path, status: f.status, side: f.status === 'removed' ? 'from' : 'to', before: from.files.get(f.path)?.file.loc || 0, after: to.files.get(f.path)?.file.loc || 0, unit: 'LOC' })),
  };
  const a = c.from.model, b = c.to.model;
  diff.metrics = [
    ['Lines of code', a.totals.loc, b.totals.loc], ['Test code (LOC)', a.totals.testLoc, b.totals.testLoc],
    ['Files', a.totals.files, b.totals.files], ['Containers', a.containers.length, b.containers.length],
    ['Components', from.components.size, to.components.size], ['Dependencies', from.dependencies.size, to.dependencies.size],
    ['External systems', a.externals.length, b.externals.length],
  ].map(([label, before, after]) => ({ label, before, after }));
  diff.elementChanges = new Map([...diff.containers, ...diff.components, ...diff.externals].map((r) => [r.canonical, r.status]));
  diff.fileChanges = new Map(c.files.map((f) => [f.path, f.status]));
  return diff;
}

function versionChange(key) {
  if (!state.comparisonSide || !state.comparisonDiff) return null;
  if (key.startsWith('file:')) return state.comparisonDiff.fileChanges.get(key.slice(5));
  const canonical = state.comparisonDiff.indexes[state.comparisonSide].ids.get(key);
  return state.comparisonDiff.elementChanges.get(canonical);
}

function otherVersionRelations() {
  const { indexes } = state.comparisonDiff;
  const current = indexes[state.comparisonSide], otherSide = state.comparisonSide === 'from' ? 'to' : 'from';
  const other = indexes[otherSide];
  return state.comparison[otherSide].model.relations.flatMap((r) => {
    const from = current.elements.get(other.ids.get(r.from))?.key, to = current.elements.get(other.ids.get(r.to))?.key;
    return from && to ? [{ from, to, weight: r.weight }] : [];
  });
}

const signed = (n) => n > 0 ? '+' + fmt(n) : n < 0 ? '−' + fmt(-n) : '0';
const deltaClass = (n) => n > 0 ? 'good' : n < 0 ? 'bad' : '';
function versionFacts(key) {
  const d = state.comparisonDiff;
  const canonical = d.indexes[state.comparisonSide].ids.get(key);
  const stats = (side) => key === 'system' ? state.comparison[side].model.totals
    : key.startsWith('file:') ? { loc: d.indexes[side].files.get(key.slice(5))?.file.loc || 0 }
    : d.indexes[side].elements.get(canonical)?.data.stats || { loc: 0, files: 0 };
  const a = stats('from'), b = stats('to'), net = b.loc - a.loc;
  return `<h3>Between selected versions</h3><p class="lede">${fmt(a.loc)} → ${fmt(b.loc)} LOC <span class="${deltaClass(net)}">(${signed(net)})</span>${a.files !== undefined ? ` · ${fmt(a.files)} → ${fmt(b.files)} files` : ''}</p>`;
}

const COMPARISON_GROUPS = { containers: 'Containers', components: 'Components', dependencies: 'Dependencies', externals: 'External systems', libraries: 'Declared libraries', files: 'Source files' };
function comparisonRows(group) {
  const rows = state.comparisonDiff[group], limit = state.comparisonLimits[group] || 50;
  if (!rows.length) return '<p class="note">No changes.</p>';
  return '<ul class="compare-rows">' + rows.slice(0, limit).map((r) =>
    `<li><button type="button" data-compare-side="${r.side}" data-compare-key="${esc(r.key)}"><span class="change-label ${r.status}">${r.status}</span><span class="compare-item">${esc(r.name)}${r.scope ? `<small>${esc(r.scope)}</small>` : ''}</span><span class="compare-numbers">${r.unit ? `${fmt(r.before)} → ${fmt(r.after)} ${r.unit}` : ''}</span></button></li>`).join('') + '</ul>' +
    (rows.length > limit ? `<button type="button" class="btn compare-more" data-compare-more="${group}">Show more (${fmt(rows.length - limit)} remaining)</button>` : '');
}

function comparisonHTML(c, diff) {
  const revision = (side) => {
    const r = c[side].revision;
    return `<strong>${side === 'from' ? 'From' : 'To'} · ${esc(r.hash.slice(0, 7))}</strong><span>${esc(r.ref)} · ${esc(r.subject)} · ${new Date(r.time).toLocaleDateString('en-US')}</span>`;
  };
  return `<div class="compare-result-heading"><div class="compare-revisions"><div>${revision('from')}</div><div>${revision('to')}</div></div><div class="seg compare-map-switch" role="group" aria-label="Version shown on the map"><button type="button" data-compare-view="from">From map</button><button type="button" data-compare-view="to">To map</button></div></div>` +
    '<div class="compare-grid"><div class="compare-metrics"><table><caption>Metrics at each commit · change = To − From</caption><thead><tr><th scope="col">Metric</th><th scope="col">From</th><th scope="col">To</th><th scope="col">Change</th></tr></thead><tbody>' +
    diff.metrics.map((r) => `<tr><th scope="row">${r.label}</th><td>${fmt(r.before)}</td><td>${fmt(r.after)}</td><td class="${deltaClass(r.after - r.before)}">${signed(r.after - r.before)}</td></tr>`).join('') +
    '</tbody></table><p class="compare-footnote">Test code measures source lines, not execution coverage.</p></div><div class="compare-changes" aria-label="Changes between Git versions">' +
    Object.entries(COMPARISON_GROUPS).map(([group, label]) => {
      const rows = diff[group], count = (status) => rows.filter((r) => r.status === status).length;
      return `<details ${group === 'components' && rows.length ? 'open' : ''}><summary>${label}<span><b class="good">+${count('added')}</b> <b class="bad">−${count('removed')}</b>${count('modified') ? ` · ${count('modified')} modified` : ''}</span></summary><div data-compare-group="${group}">${comparisonRows(group)}</div></details>`;
    }).join('') + '</div></div>';
}

function renderComparison() {
  const live = state.liveModel || state.model;
  $('#comparison').hidden = $('#compare-toggle').hidden = !!window.CARTA_MODEL || !live.git?.head;
  $('#compare-live').hidden = !state.comparisonSide;
  $('.period').hidden = !!state.comparisonSide || !live.git;
  $('.overview').hidden = !!state.comparisonSide;
  $('.chart-card').hidden = !live.git;
  $('.panel-tabs').hidden = !!state.comparisonSide || !live.git;
  document.querySelectorAll('[data-compare-view]').forEach((b) => {
    b.setAttribute('aria-pressed', String(b.dataset.compareView === state.comparisonSide));
  });
}

function showComparison(side, key) {
  if (!state.comparison) return;
  state.comparisonSide = side;
  state.selected = null; state.focus = null; state.panelTab = 'overview';
  state.initialized = false; state.fitKey = null;
  setModel(state.comparison[side].model);
  $('#live').textContent = 'Git snapshot';
  $('#live').classList.add('snapshot');
  $('#live').title = `Map at ${state.comparison[side].revision.hash}`;
  if (key?.startsWith('file:')) {
    const file = state.idx.files.get(key.slice(5));
    if (file) { navigate('component', file.comp.id); select(key); }
  } else if (key && state.idx.containers.has(key)) navigate('container', key);
  else if (key && state.idx.components.has(key)) { navigate('container', state.idx.contOf.get(key).id); select(key); }
  else if (key && state.idx.externals.has(key)) { navigate('system', null); select(key); }
}

function returnToLive() {
  state.comparisonRequest?.abort(); state.comparisonRequest = null; state.comparisonLoading = false;
  state.comparisonSide = null; state.comparison = null; state.comparisonDiff = null;
  state.selected = null; state.focus = null; state.panelTab = 'overview';
  $('#compare-submit').disabled = false; $('#compare-results').hidden = true;
  $('#compare-status').textContent = 'Choose suggestions or enter any local Git revision. Your working tree is unchanged.';
  $('#compare-status').classList.toggle('bad', false);
  state.initialized = false; state.fitKey = null;
  $('#live').classList.remove('snapshot');
  $('#live').textContent = $('#live').classList.contains('offline') ? 'Offline' : 'Live';
  $('#live').title = 'Watching the repository for changes';
  setModel(state.liveModel);
}

async function loadComparison() {
  if (state.comparisonLoading) return;
  state.comparisonLoading = true;
  const controller = new AbortController(); state.comparisonRequest = controller;
  $('#compare-submit').disabled = true;
  $('#compare-live').hidden = false;
  $('#compare-status').textContent = 'Reading the two Git versions…';
  $('#compare-status').classList.toggle('bad', false);
  try {
    const query = new URLSearchParams({ from: $('#compare-from').value.trim(), to: $('#compare-to').value.trim() });
    const res = await fetch(apiURL('api/compare', query), { signal: controller.signal });
    if (!res.ok) throw new Error((await res.text()).trim() || 'Could not load these Git versions.');
    const c = await res.json();
    if (state.comparisonRequest !== controller) return;
    state.comparison = c; state.comparisonDiff = compareVersions(c); state.comparisonLimits = {};
    $('#compare-results').innerHTML = comparisonHTML(c, state.comparisonDiff);
    $('#compare-results').hidden = false;
    $('#compare-status').textContent = 'Comparison loaded. Switch maps or select a change to explore its version.';
    showComparison('to');
  } catch (err) {
    if (state.comparisonRequest === controller) {
      $('#compare-status').textContent = err.message || 'Could not load these Git versions.';
      $('#compare-status').classList.toggle('bad', true);
    }
  } finally {
    if (state.comparisonRequest === controller) {
      state.comparisonRequest = null; state.comparisonLoading = false;
      $('#compare-submit').disabled = false;
      $('#compare-live').hidden = !state.comparisonSide;
    }
  }
}

async function loadVersions() {
  state.versionsRequest?.abort();
  const controller = new AbortController(); state.versionsRequest = controller;
  try {
    const res = await fetch(apiURL('api/versions'), { signal: controller.signal });
    if (!res.ok) throw new Error((await res.text()).trim() || 'Could not read Git versions.');
    const v = await res.json();
    if (state.versionsRequest !== controller) return;
    $('#git-versions').innerHTML = '<option value="HEAD">Current committed version</option>' +
      v.refs.map((r) => `<option value="${esc(r.ref)}">${esc(r.ref.replace(/^refs\/(heads|tags|remotes)\//, ''))} · ${esc(r.hash.slice(0, 7))}</option>`).join('') +
      v.commits.map((r) => `<option value="${esc(r.hash)}">${esc(r.hash.slice(0, 7))} · ${esc(r.subject)}</option>`).join('');
    if (!$('#compare-from').value) $('#compare-from').value = v.commits[1]?.hash || v.commits[0]?.hash || 'HEAD';
  } catch (err) {
    if (state.versionsRequest === controller) {
      $('#compare-status').textContent = err.message || 'Could not read Git versions.';
      $('#compare-status').classList.toggle('bad', true);
    }
  } finally {
    if (state.versionsRequest === controller) state.versionsRequest = null;
  }
}

function setupComparison() {
  const panel = $('#comparison'), toggle = $('#compare-toggle');
  panel.ontoggle = () => {
    toggle.setAttribute('aria-expanded', String(panel.open));
    if (panel.open) loadVersions();
    if (state.model) { renderMap(); fit(); } // the map gained or lost height
  };
  toggle.onclick = () => { panel.open = !panel.open; if (panel.open) $('#compare-from').focus(); };
  $('#compare-form').onsubmit = (e) => { e.preventDefault(); loadComparison(); };
  $('#compare-swap').onclick = () => {
    const a = $('#compare-from'), b = $('#compare-to'); [a.value, b.value] = [b.value, a.value];
  };
  $('#compare-live').onclick = returnToLive;
  $('#compare-results').onclick = (e) => {
    const view = e.target.closest('[data-compare-view]');
    if (view) { showComparison(view.dataset.compareView); return; }
    const more = e.target.closest('[data-compare-more]');
    if (more) {
      const group = more.dataset.compareMore;
      state.comparisonLimits[group] = (state.comparisonLimits[group] || 50) + 50;
      $(`[data-compare-group="${group}"]`).innerHTML = comparisonRows(group);
      return;
    }
    const row = e.target.closest('[data-compare-key]');
    if (row) showComparison(row.dataset.compareSide, row.dataset.compareKey);
  };
}

// ---------------------------------------------------------------- top bar & lifecycle

function renderTop() {
  const m = state.model;
  document.title = m.system.name + ' · carta';
  $('#repo-name').textContent = m.system.name;
  const revision = state.comparisonSide ? state.comparison[state.comparisonSide].revision : null;
  $('#repo-head').textContent = revision ? `${state.comparisonSide === 'from' ? 'From' : 'To'} · ${revision.hash.slice(0, 7)}` : m.git ? m.git.branch || 'Detached HEAD' : '';
  $('#repo-head').title = revision ? `${revision.ref} · ${revision.subject}` : m.git?.head ? `Revision ${m.git.head}` : m.git ? 'No commits yet' : '';
  document.querySelectorAll('#window button').forEach((b) => {
    b.setAttribute('aria-checked', String(b.dataset.w === state.win));
    b.tabIndex = b.dataset.w === state.win ? 0 : -1;
  });
}

function render() {
  if (!state.model) return;
  hideTip();
  state.act = computeActivity();
  if (state.focus && !state.act.commits.some((c) => c.hash === state.focus)) state.focus = null;
  renderTop();
  renderComparison();
  renderTiles();
  renderChart();
  renderCrumbs();
  renderMap();
  renderPanel();
  if (state.panelTab === 'files') syncMap();
}

// renderSelection updates what depends on the selection, leaving the map in place.
function renderSelection() {
  hideTip();
  renderPanel();
  $('#panel').scrollTop = 0;
  syncMap();
}

function setModel(m) {
  state.model = m;
  if (!m.git) state.panelTab = 'overview';
  else {
    // --days can be shorter than the saved period. Allow for DST and scan time.
    const days = Math.max(0, Math.round((Date.parse(m.generatedAt) - Date.parse(m.git.since)) / DAY));
    if (WINDOWS[state.win] > days) state.win = Object.keys(WINDOWS).filter((w) => WINDOWS[w] <= days).at(-1);
    document.querySelectorAll('#window button').forEach((b) => { b.hidden = WINDOWS[b.dataset.w] > days; });
  }
  state.cycle = null;
  state.idx = buildIndex(m);
  $('#search-open').disabled = false;
  $('#model-status').hidden = true;
  const [level, scope] = fromHash();
  if (!state.initialized || !stillValid()) { state.level = level; state.scope = scope; state.initialized = true; }
  if (state.selected && !elementInfo(state.selected)) state.selected = null;
  render();
}

function stillValid() {
  if (state.level === 'container') return state.idx.containers.has(state.scope);
  if (state.level === 'component') return state.idx.components.has(state.scope);
  return true;
}

async function poll() {
  clearTimeout(state.pollTimer);
  if (document.hidden && state.model) return; // resumes when the tab is shown
  state.modelRequest?.abort();
  const controller = new AbortController(); state.modelRequest = controller;
  try {
    const res = await fetch(apiURL('api/model'), { headers: state.etag ? { 'If-None-Match': state.etag } : {}, signal: controller.signal });
    if (state.modelRequest !== controller) return;
    if (res.status !== 200 && res.status !== 304) throw new Error('Model unavailable');
    if (res.status === 200) {
      const model = await res.json();
      if (state.modelRequest !== controller) return;
      state.liveModel = model;
      if (!state.comparisonSide) setModel(state.liveModel);
      state.etag = res.headers.get('ETag');
    } else if (!state.comparisonSide && now() >= state.act?.expires) {
      render();
    }
    $('#live').hidden = false;
    $('#live').textContent = state.comparisonSide ? 'Git snapshot' : 'Live';
    $('#live').classList.toggle('offline', false);
    $('#live').title = state.comparisonSide ? `Map at ${state.comparison[state.comparisonSide].revision.hash}` : 'Watching the repository for changes';
  } catch {
    if (state.modelRequest !== controller) return;
    $('#live').hidden = false;
    $('#live').textContent = 'Offline';
    $('#live').classList.toggle('offline', true);
    $('#live').title = 'Connection lost. Retrying automatically; showing the last available scan.';
    if (!state.model) {
      $('#model-status').innerHTML = '<strong>Couldn’t load this repository</strong><span>Check that Carta is running. Retrying automatically…</span>';
      $('#model-status').hidden = false;
    }
  } finally {
    if (state.modelRequest === controller) {
      state.modelRequest = null;
      state.pollTimer = setTimeout(poll, 30000);
    }
  }
}

function clearProject() {
  for (const key of ['modelRequest', 'versionsRequest', 'comparisonRequest']) {
    state[key]?.abort(); state[key] = null;
  }
  clearTimeout(state.pollTimer); state.pollTimer = null;
  state.model = null; state.liveModel = null; state.cycle = null; state.idx = null; state.act = null; state.graph = null; state.size = null;
  state.comparison = null; state.comparisonDiff = null; state.comparisonSide = null;
  state.comparisonLoading = false; state.comparisonLimits = {};
  state.selected = null; state.focus = null; state.panelTab = 'overview';
  state.fileQuery = ''; state.fileLimit = FILE_PAGE; state.reviewKeys = null;
  state.level = 'system'; state.scope = null; state.initialized = false; state.fitKey = null; state.etag = null;
  state.view = { x: 0, y: 0, k: 1 };
  if ($('#search-dialog').open) $('#search-dialog').close();
  $('#search-input').value = ''; $('#search-count').textContent = '';
  for (const key of ['#search-results', '#compare-results', '#git-versions', '#tiles', '#chart', '#map', '#panel', '#crumbs', '#legend']) $(key).innerHTML = '';
  $('#search-open').disabled = true;
  $('#compare-from').value = ''; $('#compare-to').value = 'HEAD';
  $('#compare-submit').disabled = false; $('#compare-results').hidden = true; $('#compare-live').hidden = true;
  $('#compare-status').textContent = 'Choose suggestions or enter any local Git revision. Your working tree is unchanged.';
  $('#compare-status').classList.toggle('bad', false);
  $('#comparison').open = false; $('#comparison').hidden = true; $('#compare-toggle').hidden = true;
  $('.overview').hidden = true; $('.period').hidden = true; $('.panel-tabs').hidden = true;
  $('#clear-selection').hidden = true; $('#repo-head').textContent = ''; $('#map-summary').textContent = '';
  $('#live').hidden = true; $('#live').classList.remove('snapshot', 'offline');
  $('#zoom-level').textContent = '100%';
  hideTip();
}

async function switchProject(id, { push = true, preserveHash = false } = {}) {
  clearProject();
  const project = state.projects.find((p) => p.id === id);
  state.project = project?.id || null;
  $('#project-select').value = state.project || '';
  $('#repo-name').textContent = project?.name || 'Repository overview';
  document.title = project ? project.name + ' · carta' : 'carta';
  $('#model-status').hidden = false;
  if (!project) {
    $('#model-status').innerHTML = state.projects.length
      ? '<strong>Choose a project</strong><span>This project is unavailable. Select a project from the list above.</span>'
      : '<strong>No projects found</strong><span>Add a project folder to the mounted directory, then reload this page.</span>';
    return;
  }
  const url = new URL(location.href);
  url.searchParams.set('project', project.id);
  if (!preserveHash) url.hash = '';
  history[push ? 'pushState' : 'replaceState'](null, '', url);
  $('#model-status').innerHTML = '<strong>Reading your project…</strong><span>Building a picture of ' + esc(project.name) + '.</span>';
  return poll();
}

async function loadProjects() {
  $('#project-picker').hidden = true;
  if (window.CARTA_MODEL) return;
  try {
    const res = await fetch('api/projects');
    if (res.status === 404) return poll();
    if (!res.ok) throw new Error('Projects unavailable');
    const list = await res.json();
    state.projectMode = !!list.multiProject;
    if (!state.projectMode) return poll();
    state.projects = list.projects;
    $('#project-picker').hidden = false;
    $('#project-select').disabled = !state.projects.length;
    $('#project-select').innerHTML = '<option value="" disabled>' + (state.projects.length ? 'Choose a project' : 'No projects found') + '</option>' +
      state.projects.map((p) => `<option value="${esc(p.id)}">${esc(p.name)}</option>`).join('');
    const requested = new URLSearchParams(location.search).get('project');
    return switchProject(requested === null ? state.projects[0]?.id : requested, { push: false, preserveHash: true });
  } catch {
    $('#model-status').innerHTML = '<strong>Couldn’t read your projects</strong><span>Check that Carta is running. Retrying automatically…</span>';
    $('#model-status').hidden = false;
    state.pollTimer = setTimeout(loadProjects, 30000);
  }
}

function restoreNavigation() {
  if (state.projectMode) {
    const requested = new URLSearchParams(location.search).get('project');
    const project = requested === null ? state.projects[0]?.id : requested;
    if (project !== state.project) return switchProject(project, { push: false, preserveHash: true });
  }
  if (state.model) { const [l, s] = fromHash(); navigate(l, s, { push: false }); }
}

function setupTop() {
  $('#project-select').onchange = () => switchProject($('#project-select').value);
  $('.skip-link').onclick = (e) => { e.preventDefault(); $('#workspace').focus(); };
  document.querySelectorAll('#window button').forEach((b) => {
    b.onclick = () => {
      state.win = b.dataset.w; store.set('carta.window', state.win);
      state.fileLimit = FILE_PAGE;
      render();
      $('#panel').scrollTop = 0;
    };
    b.onkeydown = (e) => {
      if (!['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(e.key)) return;
      e.preventDefault();
      const buttons = [...document.querySelectorAll('#window button:not([hidden])')], i = buttons.indexOf(b);
      const next = e.key === 'Home' ? 0 : e.key === 'End' ? buttons.length - 1 : (i + (e.key === 'ArrowRight' ? 1 : -1) + buttons.length) % buttons.length;
      buttons[next].click(); buttons[next].focus();
    };
  });
  $('#theme').onclick = () => {
    const dark = document.documentElement.dataset.theme ? document.documentElement.dataset.theme === 'dark' : matchMedia('(prefers-color-scheme: dark)').matches;
    document.documentElement.dataset.theme = dark ? 'light' : 'dark';
    store.set('carta.theme', document.documentElement.dataset.theme);
  };
  const saved = new URLSearchParams(location.search).get('theme') || store.get('carta.theme');
  if (saved === 'light' || saved === 'dark') document.documentElement.dataset.theme = saved;
  window.addEventListener('popstate', restoreNavigation);
  document.addEventListener('visibilitychange', () => { if (!document.hidden && state.liveModel && !state.modelRequest) poll(); });
  window.addEventListener('keydown', (e) => {
    if (e.key !== 'Escape') return;
    if ($('#search-dialog').open || !state.model) return;
    if (e.target.closest('input, textarea, [contenteditable="true"]')) return;
    if (state.focus || state.cycle) { state.focus = null; state.cycle = null; }
    else if (state.selected) state.selected = null;
    else if (state.level === 'component') { navigate('container', state.idx.contOf.get(state.scope).id); return; }
    else if (state.level === 'container' && state.model.containers.length > 1) { navigate('system', null); return; }
    renderSelection();
  });
}

setupTop();
setupComparison();
setupPanZoom();
setupPanel();
setupSearch();
if (window.CARTA_MODEL) {
  setModel(window.CARTA_MODEL);
  const live = $('#live');
  live.hidden = false;
  live.classList.add('snapshot');
  live.textContent = 'snapshot · ' + new Date(window.CARTA_MODEL.generatedAt).toLocaleString('en-US', { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' });
  live.title = 'Static export; activity is relative to this time';
} else loadProjects();
