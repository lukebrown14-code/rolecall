// Regression checks for the desktop review findings. Run ONLY against a fresh
// disposable copy of examples/workspace. This records and undoes a follow-up, then creates a fictional lead.
// ROLECALL_APP_URL='<sign-in URL>' node design/review.cjs
const assert = require('node:assert/strict')
const engine = require('./engine.cjs')

async function followUp(page) {
  const row = page.locator('.queue-row[aria-current]')
  const employer = await row.locator('strong').innerText()
  const id = await page.locator('#chosen').inputValue()
  const count = await page.locator('#rows .queue-row').count()
  let releasePost
  const pending = new Promise(resolve => { releasePost = resolve })
  let posts = 0
  const busy = async route => {
    posts++
    await pending
    await route.fulfill({status: 503, contentType: 'text/plain', body: 'Workspace busy. Try again.'})
  }
  await page.route('**/move/followed-up', busy)
  await page.locator('#record-followed-up').press('Enter')
  await page.locator('#record-followed-up[aria-disabled=true]:focus').waitFor()
  await page.keyboard.press('Enter')
  releasePost()
  await page.locator('.follow-up-error').filter({hasText: 'Workspace busy'}).waitFor()
  await page.unroute('**/move/followed-up', busy)
  assert.equal(posts, 1)
  assert.equal(await page.locator('#chosen').inputValue(), id)
  await page.locator('#record-followed-up').press('Enter')
  await page.locator('#feedback button:focus').waitFor()
  assert.notEqual(await row.locator('strong').innerText(), employer)

  // Hold a real refresh for the next employer until Undo has returned the first.
  let release
  const gate = new Promise(resolve => { release = resolve })
  const previous = page.url()
  const held = page.waitForRequest(r => r.headers()['hx-trigger'] === 'rows' && r.headers()['hx-current-url'] === previous)
  const intercept = async route => {
    const headers = route.request().headers()
    if (headers['hx-trigger'] !== 'rows' || headers['hx-current-url'] !== previous) return route.continue()
    const response = await route.fetch()
    await gate
    await route.fulfill({response})
  }
  await page.route('**/today?*', intercept)
  await page.evaluate(() => window.htmx.trigger('#rows', 'rolecall:refresh'))
  await held
  await page.locator('#feedback button').press('Enter')
  await page.waitForFunction(id => document.querySelector('#record-body').dataset.rolecallApp === id &&
    document.activeElement.id === 'record-followed-up', id)
  await page.evaluate(previous => {
    document.getElementById('rows').addEventListener('htmx:afterRequest', event => {
      if (event.detail.requestConfig.headers['HX-Current-URL'] !== previous) return
      window.refreshedRow = document.querySelector('.queue-row[aria-current]')?.id || 'missing'
    })
  }, previous)
  release()
  await page.waitForFunction(() => window.refreshedRow)
  await page.unroute('**/today?*', intercept)
  assert.equal(await page.evaluate(() => window.refreshedRow), 'row-' + id)
  assert.equal(await row.count(), 1)
  assert.equal(await page.locator('#rows .queue-row').count(), count)
  assert.equal(await page.locator('#chosen').inputValue(), id)
  assert.equal(await page.locator('.lede h1').innerText(), employer)
  assert.equal(new URL(page.url()).searchParams.get('app'), id)
}

async function submitted(page, go) {
  await go('submitted?sort=company')
  const closed = page.locator('#closed')
  assert(!await closed.evaluate(el => el.open))
  await closed.locator('summary').press('Enter')
  const last = closed.locator('.queue-row').last()
  const selected = await last.getAttribute('id')
  await last.press('Enter')
  await closed.locator('.queue-row[aria-current=true]').waitFor()
  await page.locator('#record:not(.htmx-settling) #tab-activity').press('Enter')
  await page.locator('#tab-activity[aria-pressed=true]').waitFor()
  const top = await page.locator('#rows').evaluate(el => el.scrollTop)
  await page.locator('.masthead-search').click()
  await page.locator('.queue-back').click()
  await page.locator('#tab-activity[aria-pressed=true]').waitFor()
  assert.equal(await closed.locator('.queue-row[aria-current=true]').getAttribute('id'), selected)
  assert.equal(await page.locator('#sort').inputValue(), 'company')
  await page.waitForFunction(y => document.getElementById('rows').scrollTop === y, top)
  await closed.locator('summary').press('Enter')
  await page.locator('#row-list > .queue-list .queue-row[aria-current=true]').waitFor()
  await page.locator("#closed:not([open]) > summary:focus").waitFor()
}

async function pipeline(page, go) {
  const rows = page.locator('#rows')
  const back = page.locator('[data-pane-switch]')
  for (const [width, height] of [[1440, 900], [800, 640], [640, 400], [390, 844]]) {
    await page.setViewportSize({width, height})
    await go('pipeline?layout=table')
    assert(!await page.locator('#record').isVisible())
    const headers = page.locator('.pipeline thead th')
    assert.deepEqual(await headers.allTextContents(), ['Application', 'Stage', 'Fit', 'Next step', 'When'])
    if (width === 1440) {
      assert(await rows.evaluate(e => e.clientWidth >= e.scrollWidth))
      await page.locator('#pipeline-columns summary').press('Enter')
      await page.locator('#pipeline-column-source').press('Space')
      await headers.filter({hasText: 'Source'}).waitFor()
      await page.locator('#pipeline-column-source:focus').waitFor()
      await page.keyboard.press('Escape')
      await page.locator('#pipeline-columns:not([open]) summary:focus').waitFor()
      await page.locator('.pipeline tbody .queue-row').nth(1).press('Enter')
      await page.locator('#record:visible').waitFor()
      await back.press('Enter')
      await page.locator('.pipeline:visible').waitFor()
      assert.equal(await headers.last().innerText(), 'Source')
      assert(await page.locator('#pipeline-column-source').isChecked())
    }
    if (width === 640) {
      await page.locator('#pipeline-filters').press('Enter')
      assert(await page.locator('#pipeline-fit').isVisible())
      await page.locator('#pipeline-filters').press('Enter')
      assert(!await page.locator('#pipeline-fit').isVisible())
    }
    if (await rows.evaluate(e => e.scrollWidth > e.clientWidth + 1)) {
      await rows.focus()
      await page.keyboard.press('ArrowRight')
      await page.waitForFunction(() => document.querySelector('#rows').scrollLeft > 0)
      await rows.evaluate(e => { e.scrollLeft = e.scrollWidth })
      const [name, last, pane] = await Promise.all([
        page.locator('.pipeline tbody tr:first-child .queue-row').boundingBox(),
        page.locator('.pipeline tbody tr:first-child td:last-child').boundingBox(),
        rows.boundingBox()
      ])
      assert(name.x >= pane.x && name.x + name.width <= last.x + 1, 'Company stays beside When at ' + width)
      assert(name.y >= pane.y && name.y + name.height <= pane.y + pane.height, 'First row fits at ' + width)
    }
    await page.locator('#layout-board').press('Space')
    await page.locator('#rows #row-list:not(.htmx-settling) .pipeline-board').waitFor()
    if (width === 1440) assert.equal(await rows.evaluate(e => e.scrollLeft), 0)
    if (await rows.evaluate(e => e.scrollWidth > e.clientWidth + 1)) {
      await page.locator('[data-pan="1"]').press('Enter')
      await page.waitForFunction(() => document.querySelector('#rows').scrollLeft > 0)
    }
    if (width === 1440) {
      const menu = page.locator('.pipeline-card summary').first()
      await menu.press('Enter')
      await page.keyboard.press('Escape')
      assert.equal(await page.locator('.pipeline-card details[open]').count(), 0)
      await menu.press('Enter')
      await page.locator('.pipeline-card details[open] button').first().press('Enter')
      await page.locator('#dialog[open]').waitFor()
      await page.keyboard.press('Escape')
      await page.locator('.pipeline-card .queue-row').first().press('Enter')
      await page.locator('#record:visible').waitFor()
      await back.press('Enter')
      await page.locator('.pipeline-board:visible').waitFor()
      await go('pipeline')
      assert(await page.locator('#layout-board').isChecked())
    }
  }
}

async function fields(page, selector, count) {
  const controls = page.locator(selector)
  assert.equal(await controls.count(), count)
  assert(await controls.evaluateAll(inputs => inputs.every(e => parseFloat(getComputedStyle(e).borderTopWidth) > 0)))
}

async function recovery(page, go) {
  await go('today')
  await page.locator('#today-dashboard a[hx-get]').first().press('Enter')
  await page.locator('#record-applied:focus').waitFor()
  await page.locator('#tab-activity').press('Enter')
  await page.locator('#tab-activity[aria-pressed=true]').waitFor()
  const packet = page.url()
  await page.locator('#q').fill('Acacia')
  await page.locator('.queue-empty [data-clear-filters]').waitFor()
  await page.waitForFunction(() => document.querySelector('#queue-results').textContent.length > 0)
  await page.locator('.queue-empty [data-clear-filters]').press('Enter')
  await page.locator('#tab-activity[aria-pressed=true]').waitFor()
  assert.equal(page.url(), packet)
  assert(await page.locator('#q:focus').count())
  await go('drafts')
  await page.locator('.queue-row').filter({hasText: 'Bluegum'}).press('Enter')
  await page.locator('[data-attach-target]').press('Enter')
  await page.locator('#attach-resume:focus').waitFor({state: 'attached'})
  await go('settings')
  await page.locator('#settings-main .fact button').first().press('Enter')
  await page.locator('#dialog select:focus').selectOption({label: 'Dark'})
  await page.keyboard.press('Escape')
  await page.locator('[data-keep-editing]:focus').waitFor()
  assert(!await page.locator('#dialog .button-primary').isVisible())
  await page.keyboard.press('Escape')
  await page.locator('#dialog select:focus').waitFor()
  await go('today')
  for (const width of [500, 390]) {
    await page.setViewportSize({width, height: 844})
    for (const large of [false, true]) {
      await page.evaluate(large => document.documentElement.classList.toggle('large', large), large)
      assert(await page.locator('.masthead').evaluate(e => e.scrollWidth <= e.clientWidth), 'Masthead at ' + width + ', large=' + large)
      await page.locator('.masthead-more').press('Enter')
      await page.locator('#more-panel:popover-open').waitFor()
      await page.keyboard.press('Escape')
    }
  }
  await page.locator('.queue-row').filter({hasText: 'Tidewater'}).press('Enter')
  await page.locator('#record-followed-up:focus').waitFor()
  await page.locator('[data-pane-switch]').press('Enter')
  await page.locator('.queue-row[aria-current=true]:focus').waitFor()
  await page.locator('.queue-add button').press('Enter')
  await page.locator('#dialog-body:not(.htmx-settling) #add-url:focus').waitFor()
  await page.locator('#add-company').fill('Demo Estuary')
  await page.locator('#add-title').fill('Test Engineer')
  const dateCheck = page.waitForResponse(r => r.url().includes('/leads/add/closes?'))
  await page.locator('#add-closes').fill('31 Feb')
  await dateCheck
  const save = page.locator('.add-form .button-primary')
  await save.press('Enter')
  await page.locator('#add-closes[aria-invalid=true]:focus').waitFor()
  assert(await save.evaluate(e => e.getBoundingClientRect().bottom <= innerHeight))
  await page.locator('#add-closes').fill('2027-01-15')
  await save.press('Enter')
  await page.locator('[data-saved-lead] a:focus').waitFor()
  await page.keyboard.press('Enter')
  await page.locator('.lede h1').filter({hasText: 'Demo Estuary'}).waitFor()
  await page.locator('#tab-notes').press('Enter')
  await page.getByText('No notes yet.', {exact: true}).first().waitFor()
}

async function check(page, go) {
  await go('today')
  // At 1440 px the compact work list caps at 26rem, with single-line role titles.
  const queue = page.locator('.queue')
  assert.equal((await queue.boundingBox()).width, 416)
  assert.equal(await queue.locator('.queue-title').first().evaluate(e => getComputedStyle(e).whiteSpace), 'nowrap')
  await followUp(page)
  await submitted(page, go)
  await go('leads')
  await page.locator('#record-review').press('Enter')
  await page.locator('#tab-jd:focus').waitFor()
  await page.locator('#record-start-draft').press('Enter')
  await page.locator('#dialog[open]').waitFor()
  await page.keyboard.press('Escape')
  await page.locator('#record-start-draft:focus').waitFor()
  await page.locator('#tab-interviews').press('Enter')
  await page.locator('#application-events summary').first().press('Enter')
  await fields(page, '#application-events input:visible', 8)
  await go('settings?group=This%20machine')
  await fields(page, '#settings-main input:visible', 3)
  for (const view of ['onboarding', 'evidence', 'answers', 'private', 'document']) {
    await go('profile?view=' + view)
    const current = page.locator('.directory [aria-current="page"]:visible')
    assert.equal(await current.count(), 1)
    assert((await current.getAttribute('href')).endsWith('?view=' + view))
  }
  await go('drafts')
  await page.locator('#bulk-start').press('Enter')
  await page.locator('[data-bulk-pick]:focus').waitFor()
  await page.locator('[data-bulk-cancel]').press('Enter')
  await page.locator('#bulk-start:focus').waitFor()
  await page.locator('#bulk-start').click()
  await page.locator('[data-bulk-all]').click()
  await page.locator('[data-bulk-move]').click()
  const target = page.locator('#dialog-body:not(.htmx-settling) #bulk-to')
  await page.locator('#bulk-to:focus').waitFor()
  assert.equal(await target.inputValue(), '')
  assert.equal(await page.locator('.bulk-form .button-primary:enabled').count(), 0)
  await target.selectOption({label: 'Applied'})
  await page.locator('.bulk-form [name=force]').waitFor()
  assert.match(await page.locator('.bulk-form .button-primary').innerText(), /Mark 2 applications as applied/)
  assert.match(await page.locator('.bulk-form').innerText(), /outside Rolecall/)
  await target.selectOption({label: 'Lead'})
  await page.locator('.bulk-form .button-primary').filter({hasText: 'Confirm move'}).waitFor()
  assert.equal(await page.locator('#bulk-applied-note').count(), 0)
  await page.keyboard.press('Escape')
  await recovery(page, go)
  await pipeline(page, go)
}

;(async () => {
  const browser = await engine.launch()
  try {
    const page = await browser.newPage({viewport: {width: 1440, height: 900}})
    page.setDefaultTimeout(10000)
    await page.goto(process.env.ROLECALL_APP_URL)
    await page.waitForURL(/\/today/)
    const base = page.url().split('/today')[0]
    await check(page, async path => {
      await page.goto(base + '/' + path)
      await page.waitForLoadState('networkidle')
    })
    console.log(engine.name + ': desktop review checks passed')
  } finally {
    await browser.close()
  }
})().catch(error => { console.error(error); process.exitCode = 1 })
