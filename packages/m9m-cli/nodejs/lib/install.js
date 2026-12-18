'use strict';
/**
 * Release-binary installer for @neul-labs/m9m-cli.
 *
 * Downloads the m9m binary for this platform from the GitHub release that
 * matches the package version, verifies it against the release's
 * `<artifact>.sha256` file, and installs it atomically. Plain CommonJS with
 * no dependencies, so `bin/m9m.js` works without a build step.
 *
 * Environment:
 *   M9M_BINARY_PATH        use this binary; never download
 *   M9M_VERSION            release to install (default: the package version)
 *   M9M_DOWNLOAD_BASE_URL  mirror serving <base>/v<version>/<artifact>[.sha256]
 *                          (default https://github.com/neul-labs/m9m/releases/download)
 *   M9M_INSTALL_DIR        where to install (default <package>/vendor, falling
 *                          back to ~/.m9m/bin/<version> when not writable)
 *   M9M_SKIP_DOWNLOAD=1    postinstall does nothing (the launcher still
 *                          downloads on first run unless M9M_BINARY_PATH is set)
 */

const crypto = require('crypto');
const fs = require('fs');
const http = require('http');
const https = require('https');
const os = require('os');
const path = require('path');

const PKG_DIR = path.join(__dirname, '..');
const DEFAULT_BASE_URL = 'https://github.com/neul-labs/m9m/releases/download';

function packageVersion() {
  try {
    return require(path.join(PKG_DIR, 'package.json')).version;
  } catch (_) {
    return '0.0.0';
  }
}

function releaseVersion() {
  return (process.env.M9M_VERSION || packageVersion()).replace(/^v/, '');
}

/** Maps Node's platform/arch to the release artifact name. */
function artifactName(platform = os.platform(), arch = os.arch()) {
  const osName = { darwin: 'darwin', linux: 'linux', win32: 'windows' }[platform];
  const archName = { x64: 'amd64', arm64: 'arm64' }[arch];
  if (!osName || !archName || (osName === 'windows' && archName !== 'amd64')) {
    throw new Error(
      `m9m has no release binary for ${platform}/${arch}. ` +
        'Build it from source (https://github.com/neul-labs/m9m) and set M9M_BINARY_PATH.'
    );
  }
  return `m9m-${osName}-${archName}${osName === 'windows' ? '.exe' : ''}`;
}

function binaryFileName() {
  return os.platform() === 'win32' ? 'm9m.exe' : 'm9m';
}

function installDirs(version) {
  if (process.env.M9M_INSTALL_DIR) return [process.env.M9M_INSTALL_DIR];
  return [path.join(PKG_DIR, 'vendor'), path.join(os.homedir(), '.m9m', 'bin', version)];
}

/** Returns the installed binary path, or null when none is installed. */
function installedBinary(version = releaseVersion()) {
  if (process.env.M9M_BINARY_PATH) return process.env.M9M_BINARY_PATH;
  for (const dir of installDirs(version)) {
    const p = path.join(dir, binaryFileName());
    const stamp = path.join(dir, '.version');
    if (fs.existsSync(p) && readFile(stamp) === version) return p;
  }
  return null;
}

function readFile(p) {
  try {
    return fs.readFileSync(p, 'utf8').trim();
  } catch (_) {
    return null;
  }
}

function get(url, redirects = 5) {
  return new Promise((resolve, reject) => {
    const client = url.startsWith('https:') ? https : http;
    const req = client.get(url, { headers: { 'User-Agent': 'm9m-cli-npm' } }, (res) => {
      if ([301, 302, 303, 307, 308].includes(res.statusCode) && res.headers.location) {
        res.resume();
        if (redirects <= 0) return reject(new Error(`too many redirects fetching ${url}`));
        return resolve(get(new URL(res.headers.location, url).toString(), redirects - 1));
      }
      if (res.statusCode !== 200) {
        res.resume();
        return reject(new Error(`GET ${url}: HTTP ${res.statusCode}`));
      }
      const chunks = [];
      res.on('data', (c) => chunks.push(c));
      res.on('end', () => resolve(Buffer.concat(chunks)));
      res.on('error', reject);
    });
    req.on('error', reject);
    req.setTimeout(120000, () => req.destroy(new Error(`timed out fetching ${url}`)));
  });
}

/** Parses a sha256sum/shasum line ("<hex>  <name>") or a bare hex digest. */
function parseChecksum(text, artifact) {
  const lines = String(text).split(/\r?\n/).map((l) => l.trim()).filter(Boolean);
  for (const line of lines) {
    const [hex, name] = line.split(/\s+/);
    const file = name ? name.replace(/^\*/, '') : null;
    if (/^[0-9a-fA-F]{64}$/.test(hex) && (!file || path.basename(file) === artifact)) {
      return hex.toLowerCase();
    }
  }
  throw new Error(`no SHA-256 for ${artifact} in its checksum file`);
}

/**
 * Downloads, verifies and installs the binary. Returns its path. A checksum
 * mismatch or a missing checksum file is an error: nothing is installed.
 */
async function install({ version = releaseVersion(), log = () => {} } = {}) {
  if (process.env.M9M_BINARY_PATH) return process.env.M9M_BINARY_PATH;
  const artifact = artifactName();
  const base = (process.env.M9M_DOWNLOAD_BASE_URL || DEFAULT_BASE_URL).replace(/\/+$/, '');
  const url = `${base}/v${version}/${artifact}`;

  log(`downloading ${url}`);
  const [body, sums] = await Promise.all([get(url), get(`${url}.sha256`)]);
  const want = parseChecksum(sums, artifact);
  const got = crypto.createHash('sha256').update(body).digest('hex');
  if (got !== want) {
    throw new Error(`checksum mismatch for ${artifact}: expected ${want}, got ${got}`);
  }

  let lastErr;
  for (const dir of installDirs(version)) {
    try {
      fs.mkdirSync(dir, { recursive: true });
      const dest = path.join(dir, binaryFileName());
      const tmp = `${dest}.${process.pid}.tmp`;
      fs.writeFileSync(tmp, body, { mode: 0o755 });
      fs.renameSync(tmp, dest);
      fs.writeFileSync(path.join(dir, '.version'), version + '\n');
      log(`installed m9m ${version} (sha256 ${got}) to ${dest}`);
      return dest;
    } catch (err) {
      lastErr = err;
    }
  }
  throw lastErr || new Error('no writable install directory');
}

/** Returns an installed binary, downloading it first when needed. */
async function ensureBinary(opts = {}) {
  return installedBinary(opts.version) || install(opts);
}

module.exports = {
  artifactName,
  ensureBinary,
  install,
  installedBinary,
  parseChecksum,
  releaseVersion,
};

if (require.main === module) {
  // postinstall: never fail `npm install`; the launcher retries on first run.
  if (process.env.M9M_SKIP_DOWNLOAD || process.env.M9M_BINARY_PATH) process.exit(0);
  install({ log: (m) => console.log(`[m9m] ${m}`) }).catch((err) => {
    console.warn(`[m9m] binary download failed: ${err.message}`);
    console.warn('[m9m] `m9m` will retry on first run; set M9M_BINARY_PATH to use your own build.');
  });
}
