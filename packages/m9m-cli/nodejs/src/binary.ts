/**
 * Binary lookup for the m9m Node.js SDK. Downloading and checksum
 * verification live in lib/install.js, shared with the `m9m` launcher.
 */

// eslint-disable-next-line @typescript-eslint/no-var-requires
const installer = require('../lib/install');

/**
 * Downloads the m9m release binary for this platform, verifies it against the
 * release's SHA-256 checksum, and returns its path.
 */
export async function downloadBinary(version?: string): Promise<string> {
  return installer.install(version ? { version: version.replace(/^v/, '') } : {});
}

/** Returns the installed binary path, or throws when none is installed. */
export function getBinaryPath(): string {
  const p: string | null = installer.installedBinary();
  if (p) {
    return p;
  }
  throw new Error(
    'm9m binary not found. Run `npx m9m version` (downloads it), call downloadBinary(), or set M9M_BINARY_PATH.'
  );
}
