// Suites share the fixture port and intentionally run serially.
const { spawnSync } = require('node:child_process');
const { readdirSync } = require('node:fs');
const path = require('node:path');
const dir = path.join(__dirname, 'e2e');
const suites = readdirSync(dir).filter(name => name.endsWith('-ui.cjs')).sort();
let failed = 0;
for (const suite of suites) {
  console.log(`\nRunning ${suite}`);
  const result = spawnSync(process.execPath, [path.join(dir, suite)], { stdio: 'inherit', env: process.env });
  if (result.error || result.status !== 0) {
    failed++;
    console.error(`${suite} failed: ${result.error?.message ?? result.status ?? result.signal}`);
  }
}
console.log(`\nUI suites: ${suites.length - failed}/${suites.length} passed`);
process.exitCode = failed ? 1 : 0;
