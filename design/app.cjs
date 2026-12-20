// Loads the main screens of the running Desktop app (browser mode) in light and dark and
// fails on console errors, page errors, failed requests and HTTP errors. Screenshots go to
// a temp folder (or ROLECALL_SHOTS), never into the repo.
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

// Screens as drawn by the app. A record is a Today row opened by its link.
const screens = [
  ['today', 'today', 'Today'],
  ['leads', 'leads', 'Leads'],
  ['drafts', 'drafts', 'Drafts'],
  ['submitted', 'submitted', 'Submitted'],
  ['pipeline', 'pipeline?layout=table', 'Pipeline'],
  ['board', 'pipeline?layout=board', 'Pipeline'],
  ['search-all', 'search', 'Search all'],
  ['record', 'today', null],
  ['stats', 'stats', 'Stats'],
  ['profile', 'profile', 'Profile'],
  ['settings', 'settings', 'Settings'],
  ['help', 'settings/help', 'Help'],
]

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
      for (const [name, route, h1] of screens) {
        leaving = true
        where = name
        await page.goto(new URL(route, base).href, {waitUntil: 'load'})
        leaving = false
        await page.waitForLoadState('networkidle').catch(() => {})
        await page.evaluate(() => document.fonts.ready)
        assert.equal(await page.evaluate(() => getComputedStyle(document.body).fontSize), '16px')
        if (name === 'pipeline' || name === 'board') {
          assert(!await page.locator('#record').isVisible(), 'Pipeline starts in full-width comparison')
          if (name === 'pipeline') {
            const headers = await page.locator('.pipeline thead th:visible').allTextContents()
            assert.deepEqual(headers.map(h => h.trim()), ['Application', 'Stage', 'Fit', 'Next step', 'When'])
          } else {
            await page.locator('.pipeline-card').first().waitFor()
          }
        }
        if (name === 'submitted') {
          // The compact reference fixes these proportions at 1280 × 800.
          const dimensions = await page.evaluate(() =>
            ['.masthead', '.queue', '#record', '.company-mark', '.spread > .rail', '.queue-list .queue-row'].map(selector => {
              const {width, height, right} = document.querySelector(selector).getBoundingClientRect()
              return {width, height, right}
            }))
          const [header, queue, sheet, mark, rail, firstRow] = dimensions
          assert.equal(header.height, 76)
          assert.equal(Math.round(queue.width), 395)
          assert.equal(Math.round(1280 - sheet.right), 18)
          assert.equal(Math.round(rail.width), 326)
          assert.equal(Math.round(firstRow.height), 88)
          assert.equal(mark.width, 36)
          assert.equal(mark.height, 36)
          assert.equal(await page.locator('#closed').evaluate(el => el.open), false)
          assert.equal(await page.locator('.queue-row[aria-current]').count(), 1)
        }
        if (h1) {
          assert.equal(await page.locator('h1').first().innerText(), h1)
        } else {
          // Exercise a real row in this workspace, including the expired group on quiet days.
          const choices = page.locator('#row-list a[id^="row-"]')
          const row = choices.nth(await choices.count() > 1 ? 1 : 0)
          const id = (await row.getAttribute('id')).slice('row-'.length)
          if (!await row.isVisible()) await page.locator('#expired summary').click()
          await row.press('Enter')
          await page.waitForFunction(id => document.querySelector('#record-body').dataset.rolecallApp === id &&
            document.activeElement.closest('#record'), id)
          assert.equal(await page.locator('.queue-row[aria-current]').count(), 1)
          assert(await page.locator('.lede h1').innerText(), 'a record shows an employer')
          const task = await page.locator('.record-task').boundingBox()
          const reading = await page.locator('.reading').boundingBox()
          assert(task.y + task.height <= reading.y, 'the task precedes the reading tabs')
        }
        assert.equal(await page.evaluate(() => matchMedia('(prefers-color-scheme: dark)').matches), scheme === 'dark')
        const overflow = await page.evaluate(() => document.documentElement.scrollWidth > document.documentElement.clientWidth)
        if (overflow) note('page scrolls sideways at 1280 x 800')
        await page.screenshot({path: path.join(shots, `${name}-${scheme}.png`)})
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
