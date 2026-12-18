/**
 * Installer and launcher tests against a local fake release server.
 * No network: M9M_DOWNLOAD_BASE_URL points at 127.0.0.1.
 */
const { describe, it, before, after } = require('node:test');
const assert = require('node:assert');
const crypto = require('node:crypto');
const fs = require('node:fs');
const http = require('node:http');
const os = require('node:os');
const path = require('node:path');
const { spawn } = require('node:child_process');

// Async spawn: the fake release server runs in this process, so a blocking
// spawnSync would deadlock it.
function run(args, opts) {
  return new Promise((resolve) => {
    const child = spawn(process.execPath, args, { env: opts.env });
    let stdout = '';
    let stderr = '';
    child.stdout.on('data', (d) => (stdout += d));
    child.stderr.on('data', (d) => (stderr += d));
    child.on('close', (status) => resolve({ status, stdout, stderr }));
  });
}

const PKG = path.join(__dirname, '..');
const installer = require(path.join(PKG, 'lib', 'install.js'));

const unix = process.platform !== 'win32';
const FAKE = '#!/bin/sh\necho "fake m9m $*"\nexit 3\n';

describe('@neul-labs/m9m-cli installer', { skip: !unix && 'fake binary is a shell script' }, () => {
  let server;
  let base;
  let tmp;
  let badSum = false;
  const artifact = installer.artifactName();

  before(async () => {
    tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'm9m-npm-'));
    server = http.createServer((req, res) => {
      const body = Buffer.from(FAKE);
      const sum = crypto.createHash('sha256').update(badSum ? 'x' : body).digest('hex');
      if (req.url === `/v1.2.3/${artifact}`) return res.end(body);
      if (req.url === `/v1.2.3/${artifact}.sha256`) return res.end(`${sum}  ${artifact}\n`);
      if (req.url.startsWith('/redirect/')) {
        res.writeHead(302, { location: req.url.slice('/redirect'.length) });
        return res.end();
      }
      res.statusCode = 404;
      res.end();
    });
    await new Promise((r) => server.listen(0, '127.0.0.1', r));
    base = `http://127.0.0.1:${server.address().port}`;
  });

  after(() => {
    server.close();
    fs.rmSync(tmp, { recursive: true, force: true });
  });

  function env(extra) {
    const e = { ...process.env, M9M_DOWNLOAD_BASE_URL: base, M9M_VERSION: '1.2.3', ...extra };
    delete e.M9M_BINARY_PATH;
    return e;
  }

  it('maps platforms to release artifacts', () => {
    assert.strictEqual(installer.artifactName('linux', 'x64'), 'm9m-linux-amd64');
    assert.strictEqual(installer.artifactName('darwin', 'arm64'), 'm9m-darwin-arm64');
    assert.strictEqual(installer.artifactName('win32', 'x64'), 'm9m-windows-amd64.exe');
    assert.throws(() => installer.artifactName('freebsd', 'x64'), /M9M_BINARY_PATH/);
  });

  it('parses sha256sum, shasum and bare digests', () => {
    const hex = 'a'.repeat(64);
    assert.strictEqual(installer.parseChecksum(`${hex}  m9m-linux-amd64\n`, 'm9m-linux-amd64'), hex);
    assert.strictEqual(installer.parseChecksum(`${hex} *m9m-linux-amd64`, 'm9m-linux-amd64'), hex);
    assert.strictEqual(installer.parseChecksum(hex, 'm9m-linux-amd64'), hex);
    assert.throws(() => installer.parseChecksum(`${hex}  other`, 'm9m-linux-amd64'));
  });

  it('refuses a binary whose checksum does not match', async () => {
    badSum = true;
    const dir = path.join(tmp, 'bad');
    const r = await run([path.join(PKG, 'bin', 'm9m.js'), 'version'], {
      env: env({ M9M_INSTALL_DIR: dir }),
      encoding: 'utf8',
    });
    badSum = false;
    assert.strictEqual(r.status, 1);
    assert.match(r.stderr, /checksum mismatch/);
    assert.ok(!fs.existsSync(path.join(dir, 'm9m')));
  });

  it('downloads, verifies and runs the binary with args and exit status', async () => {
    const dir = path.join(tmp, 'ok');
    const r = await run([path.join(PKG, 'bin', 'm9m.js'), 'mcp', '--flag'], {
      env: env({ M9M_INSTALL_DIR: dir }),
      encoding: 'utf8',
    });
    assert.strictEqual(r.stdout.trim(), 'fake m9m mcp --flag');
    assert.strictEqual(r.status, 3);
    assert.strictEqual(fs.readFileSync(path.join(dir, '.version'), 'utf8').trim(), '1.2.3');
    // Second run uses the installed copy (server not needed).
    const again = await run([path.join(PKG, 'bin', 'm9m.js')], {
      env: env({ M9M_INSTALL_DIR: dir, M9M_DOWNLOAD_BASE_URL: 'http://127.0.0.1:1' }),
      encoding: 'utf8',
    });
    assert.strictEqual(again.stdout.trim(), 'fake m9m');
  });

  it('follows release redirects', async () => {
    process.env.M9M_INSTALL_DIR = path.join(tmp, 'redirect');
    process.env.M9M_DOWNLOAD_BASE_URL = `${base}/redirect`;
    try {
      const bin = await installer.install({ version: '1.2.3' });
      assert.strictEqual(fs.readFileSync(bin, 'utf8'), FAKE);
    } finally {
      delete process.env.M9M_INSTALL_DIR;
      delete process.env.M9M_DOWNLOAD_BASE_URL;
    }
  });

  it('M9M_BINARY_PATH skips the download', async () => {
    const fake = path.join(tmp, 'own-m9m');
    fs.writeFileSync(fake, FAKE, { mode: 0o755 });
    const r = await run([path.join(PKG, 'bin', 'm9m.js'), 'x'], {
      env: { ...env({ M9M_INSTALL_DIR: path.join(tmp, 'none') }), M9M_BINARY_PATH: fake },
      encoding: 'utf8',
    });
    assert.strictEqual(r.stdout.trim(), 'fake m9m x');
    assert.ok(!fs.existsSync(path.join(tmp, 'none')));
  });
});
