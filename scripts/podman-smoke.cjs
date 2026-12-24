// Build first: podman build -t localhost/carta:latest .
// Run: node scripts/podman-smoke.cjs [image]
const assert = require('node:assert/strict');
const { execFileSync } = require('node:child_process');
const { mkdtempSync, mkdirSync, writeFileSync, rmSync } = require('node:fs');
const { tmpdir } = require('node:os');
const { join } = require('node:path');
const { setTimeout: delay } = require('node:timers/promises');

const image = process.argv[2] || 'localhost/carta:latest';
const podman = (...args) => execFileSync('podman', args, { encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'] }).trim();
const root = mkdtempSync(join(tmpdir(), 'carta-podman-'));
let container;

function project(name, lines) {
  const dir = join(root, name);
  mkdirSync(dir);
  writeFileSync(join(dir, 'main.py'), lines);
  const git = (...args) => execFileSync('git', ['-C', dir, ...args], {
    env: { ...process.env, GIT_AUTHOR_NAME: 'Carta smoke test', GIT_COMMITTER_NAME: 'Carta smoke test',
      GIT_AUTHOR_EMAIL: 'jmlero@hotmail.com', GIT_COMMITTER_EMAIL: 'jmlero@hotmail.com' },
    stdio: 'pipe',
  });
  git('init', '-q', '-b', 'main');
  git('add', '.');
  git('commit', '-q', '-m', 'First');
  git('tag', 'first');
  writeFileSync(join(dir, 'main.py'), lines + '\nprint("updated")\n');
  git('add', '.');
  git('commit', '-q', '-m', 'Second');
  return dir;
}

async function main() {
  const alpha = project('alpha', 'print("alpha")\n');
  project('beta', 'print("beta")\nprint("extra")\n');
  container = podman('run', '-d', '--rm', '--pull=never', '--read-only', '--userns=keep-id',
    '--cap-drop=ALL', '--security-opt=no-new-privileges',
    '-p', '127.0.0.1::4848', '-v', root + ':/projects:ro', image);
  const base = 'http://' + podman('port', container, '4848/tcp');
  const get = async (path) => {
    const res = await fetch(base + path, { signal: AbortSignal.timeout(30000) });
    assert.equal(res.status, 200, path + ': ' + (res.ok ? '' : await res.text()));
    return { value: await res.json(), etag: res.headers.get('etag') };
  };
  for (let i = 0; ; i++) {
    try { await get('/api/projects'); break; }
    catch (err) { if (i === 39) throw err; await delay(250); }
  }
  const list = (await get('/api/projects')).value;
  assert.equal(list.multiProject, true);
  assert.deepEqual(list.projects.map((p) => p.id), ['alpha', 'beta']);
  const a = await get('/api/model?project=alpha');
  const b = await get('/api/model?project=beta');
  assert.equal(a.value.system.name, 'alpha');
  assert.equal(b.value.system.name, 'beta');
  assert.notEqual(a.etag, b.etag);
  assert.ok(a.value.git.commits.length >= 2, 'Git history must work on the read-only mount');
  const versions = (await get('/api/versions?project=beta')).value;
  assert.equal(versions.commits.length, 2);
  const comparison = (await get('/api/compare?project=beta&from=first&to=HEAD')).value;
  assert.equal(comparison.to.model.system.name, 'beta');
  assert.ok(comparison.to.model.totals.loc > comparison.from.model.totals.loc);
  assert.equal((await get('/api/model?project=alpha')).value.system.name, 'alpha');
  const traversal = await fetch(base + '/api/model?project=..');
  assert.equal(traversal.status, 400);
  assert.equal((await fetch(base + '/')).status, 200);
  assert.match(podman('exec', container, 'id', '-u'), /^[1-9]\d*$/);
  assert.throws(() => podman('exec', container, 'touch', '/projects/alpha/container-write'),
    /Read-only file system/);
  writeFileSync(join(alpha, 'main.py'), 'print("alpha")\nprint("updated")\nprint("live")\n');
  await delay(2100);
  const updated = await get('/api/model?project=alpha');
  assert.ok(updated.value.totals.loc > a.value.totals.loc, 'Host edits must appear in the live map');
  console.log('Podman smoke passed: project switching, Git versions/comparison, live edits, and read-only non-root access.');
}

main().catch((err) => { console.error(err); process.exitCode = 1; }).finally(() => {
  if (container) podman('stop', '-t', '1', container);
  rmSync(root, { recursive: true, force: true });
});
