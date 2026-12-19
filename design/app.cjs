// Loads the main screens of the running Desktop app (browser mode) in light and dark and
// fails on console errors, page errors, failed requests and HTTP errors. Screenshots go to
// a temp folder (or ROLECALL_SHOTS), never into the repo.
//
//   rolecall --browser --no-open --dir <copy of fixtures/workspace>   # prints the sign-in URL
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

// Screens as drawn by the app. A record is a Today row opened by its link.
const screens = [
  ['today', 'today', 'Today'],
  ['leads', 'leads', 'Leads'],
  ['drafts', 'drafts', 'Drafts'],
  ['pipeline', 'pipeline', 'Pipeline'],
  ['search-all', 'search', 'Search all'],
  ['record', 'today?app=SWE%2Ffern', null],
  ['stats', 'stats', 'Stats'],
  ['profile', 'profile', 'Profile'],
  ['settings', 'settings', 'Settings'],
]

;(async () => {
  const browser = await engine.launch()
  const problems = []
  try {
    for (const scheme of ['light', 'dark']) {
      const context = await browser.newContext({colorScheme: scheme, viewport: {width: 1280, height: 800}})
      const page = await context.newPage()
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

      leaving = true // the sign-in page redirects at once, which cancels its own icon
      await page.goto(signIn)
      await page.waitForURL(/\/today/)
      const base = new URL(page.url()).pathname.replace(/today.*$/, '')
      for (const [name, route, h1] of screens) {
        leaving = true
        where = name
        await page.goto(new URL(base + route, page.url()).href, {waitUntil: 'load'})
        leaving = false
        await page.waitForLoadState('networkidle').catch(() => {})
        const heading = await page.locator('h1').first().innerText()
        if (h1) assert.equal(heading, h1)
        else assert(heading.trim(), 'a record shows a heading')
        assert.equal(await page.evaluate(() => matchMedia('(prefers-color-scheme: dark)').matches), scheme === 'dark')
        const overflow = await page.evaluate(() => document.documentElement.scrollWidth > document.documentElement.clientWidth)
        if (overflow) note('page scrolls sideways at 1280 x 800')
        await page.screenshot({path: path.join(shots, `${name}-${scheme}.png`)})
      }
      await context.close()
    }
  } finally {
    await browser.close()
  }
  if (problems.length) {
    console.error(problems.join('\n'))
    process.exit(1)
  }
  console.log(`${engine.name}: ${screens.length} screens x 2 themes passed. Screenshots in ${shots}`)
})().catch(e => { console.error(e); process.exit(1) })
