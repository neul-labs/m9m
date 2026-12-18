#!/usr/bin/env node
'use strict';
// `m9m` launcher: runs the verified release binary with the same arguments,
// stdio and exit status (so `npx -y @neul-labs/m9m-cli mcp` is a working
// stdio MCP server). Downloads the binary on first run if postinstall was
// skipped.
const { spawn } = require('child_process');
const { ensureBinary } = require('../lib/install');

ensureBinary({ log: (m) => process.stderr.write(`[m9m] ${m}\n`) })
  .then((bin) => {
    const child = spawn(bin, process.argv.slice(2), { stdio: 'inherit', windowsHide: true });
    for (const sig of ['SIGINT', 'SIGTERM', 'SIGHUP']) {
      process.on(sig, () => child.kill(sig));
    }
    child.on('error', (err) => {
      process.stderr.write(`[m9m] cannot run ${bin}: ${err.message}\n`);
      process.exit(127);
    });
    child.on('exit', (code, signal) => {
      if (signal) {
        process.removeAllListeners(signal);
        process.kill(process.pid, signal);
        return;
      }
      process.exit(code === null ? 1 : code);
    });
  })
  .catch((err) => {
    process.stderr.write(`[m9m] ${err.message}\n`);
    process.exit(1);
  });
