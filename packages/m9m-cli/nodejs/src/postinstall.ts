/**
 * Kept for compatibility: the package's postinstall now runs lib/install.js.
 */
// eslint-disable-next-line @typescript-eslint/no-var-requires
const installer = require('../lib/install');

installer
  .install({ log: (m: string) => console.log(`[m9m] ${m}`) })
  .catch((err: Error) => console.warn(`[m9m] binary download failed: ${err.message}`));
