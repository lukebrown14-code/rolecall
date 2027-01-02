// Loads the screens of the running Desktop app (browser mode) in light and dark and fails on
// console errors, page errors, failed requests, HTTP errors, sideways scroll and a heading
// that is not the screen's. Screenshots go to a temp folder (or ROLECALL_SHOTS), never into
// the repo.
//
//   rolecall --browser --no-open --dir <copy of examples/workspace>   # prints the sign-in URL
//   ROLECALL_APP_URL='<that URL>' [ROLECALL_BROWSER=webkit] node design/app.cjs
//
// Use a copy of the Test Workspace: the app can write to it.
const engine = require('./engine.cjs')
const assert = require('node:assert/strict')
const fs = require('node:fs')
const os = require('node:os')
const path = require('node:path')

const signIn = process.env.ROLECALL_APP_URL
if (!signIn) throw new Error('Set ROLECALL_APP_URL to the sign-in URL that `rolecall --browser --no-open` prints.')
const shots = process.env.ROLECALL_SHOTS || path.join(os.tmpdir(), 'rolecall-app-' + engine.name)
fs.mkdirSync(shots, {recursive: true})

// Name, address and heading. Today's heading is the date, and a record's is its employer.
const screens = [
  ['today', 'today', /^\w+ \d+ \w+$/],
  ['leads', 'leads', /^Leads$/],
  ['preparing', 'preparing', /^Preparing$/],
  ['waiting', 'waiting', /^Waiting to hear$/],
  ['interviews', 'interviews', /^Interviews & offers$/],
  ['applications', 'applications', /^All applications$/],
  ['record', null, /./],
  ['search', 'search', /^Search$/],
  ['going', 'stats', /^How it’s going$/],
  ['profile', 'profile', /./],
  ['settings', 'settings', /./],
  ['help', 'help', /^Help$/],
]
const sizes = [[1280, 800], [820, 800]] // and a narrow window

;(async () => {
  const browser = await engine.launch()
  const problems = []
  try {
    // Browser sign-in links are single-use. Inspect both themes in one session.
    const context = await browser.newContext({viewport: {width: 1280, height: 800}})
    let base
    for (const scheme of ['light', 'dark']) {
      const page = await context.newPage()
      await page.emulateMedia({colorScheme: scheme})
      page.setDefaultTimeout(5000)
      let where = 'sign-in'
      const note = text => problems.push(`[${engine.name} ${scheme} ${where}] ${text}`)
      page.on('console', m => { if (m.type() === 'error') note('console error: ' + m.text()) })
      page.on('pageerror', e => note('page error: ' + e.message))
      let leaving = false
      page.on('requestfailed', r => {
        // Leaving a page cancels what it still has in flight, and closes its event stream.
        // That is the browser tidying up, not a failed request.
        if (leaving && /abort|cancel/i.test(r.failure()?.errorText ?? '')) return
        note(`request failed: ${r.method()} ${r.url()} (${r.failure()?.errorText})`)
      })
      page.on('response', r => { if (r.status() >= 400) note(`HTTP ${r.status()}: ${r.url()}`) })

      if (!base) {
        leaving = true // the sign-in page redirects at once, which cancels its own icon
        await page.goto(signIn)
        await page.waitForURL(/\/today/)
        base = new URL('.', page.url())
      }
      let record
      for (const [name, route, heading] of screens) {
        leaving = true
        where = name
        await page.goto(route === null ? record : new URL(route, base).href, {waitUntil: 'load'})
        leaving = false
        await page.waitForLoadState('networkidle').catch(() => {})
        await page.evaluate(() => document.fonts.ready)
        assert.match((await page.locator('h1').first().innerText()).trim(), heading, name)
        if (name === 'applications') record = await page.locator('main a[href*="app="]').first().evaluate(a => a.href)
        assert.equal(await page.locator('.spine').count(), 1, name + ' has the side menu')
        assert.equal(await page.evaluate(() => matchMedia('(prefers-color-scheme: dark)').matches), scheme === 'dark')
        for (const [width, height] of sizes) {
          await page.setViewportSize({width, height})
          if (await page.evaluate(() => document.documentElement.scrollWidth > document.documentElement.clientWidth)) {
            note(`page scrolls sideways at ${width} x ${height}`)
          }
          await page.screenshot({path: path.join(shots, `${name}-${scheme}-${width}.png`)})
        }
        await page.setViewportSize({width: 1280, height: 800})
      }
      leaving = true
      await page.close()
    }
    await context.close()
  } finally {
    await browser.close()
  }
  if (problems.length) {
    console.error(problems.join('\n'))
    process.exit(1)
  }
  console.log(`${engine.name}: ${screens.length} screens x 2 themes passed. Screenshots in ${shots}`)
})().catch(e => { console.error(e); process.exit(1) })
