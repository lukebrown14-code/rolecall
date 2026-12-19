// Shared by every design/*.cjs script: picks the browser engine from the environment.
//   ROLECALL_BROWSER=chromium (default) | webkit
//   PLAYWRIGHT_PATH  Playwright package directory (default: this workstation's install)
//   CHROMIUM_PATH    Chromium executable (default /usr/bin/chromium); Chromium only.
// WebKit uses Playwright's own download (`npx playwright install webkit`).
const playwright = require(process.env.PLAYWRIGHT_PATH || '/usr/lib/node_modules/@playwright/cli/node_modules/playwright')
const name = (process.env.ROLECALL_BROWSER || 'chromium').toLowerCase()
if (!['chromium', 'webkit'].includes(name)) throw new Error('ROLECALL_BROWSER must be chromium or webkit, got ' + name)
const launch = () => playwright[name].launch(name === 'chromium' ? {executablePath: process.env.CHROMIUM_PATH || '/usr/bin/chromium'} : {})
// Reference screenshots are Chromium's. WebKit runs write to a temp folder instead, so they
// never replace the committed images.
const fs = require('node:fs')
const shots = name === 'chromium' ? __dirname + '/approved/screenshots' : require('node:path').join(require('node:os').tmpdir(), 'rolecall-' + name + '-shots')
fs.mkdirSync(shots, {recursive: true})
module.exports = {name, launch, shots}
