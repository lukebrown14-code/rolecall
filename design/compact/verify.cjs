// Run against the reference directly from disk, without a Workspace.
const assert = require('node:assert/strict')
const { pathToFileURL } = require('node:url')
const { launch } = require('../engine.cjs')

async function verify(browser) {
  const page = await browser.newPage({ offline: true, reducedMotion: 'reduce' })
  page.setDefaultTimeout(3000)
  const errors = []
  page.on('pageerror', (e) => errors.push(e.message))
  page.on('requestfailed', (req) => errors.push(req.url()))
  const url = pathToFileURL(__dirname + '/index.html').href
  const screen = page.locator('.screen')
  for (const width of [1280, 1440]) {
    await page.setViewportSize({ width, height: width === 1280 ? 800 : 900 })
    for (const key of ['today', 'table', 'board', 'components', 'submitted']) {
      await page.goto(url + '#' + key)
      await page.locator('.viewer a[aria-current][href="#' + key + '"]').waitFor()
      await page.evaluate(() => document.fonts.ready)
      assert(await page.evaluate(() => document.fonts.check('600 16px "Hanken Grotesk"')))
      const overflow = await screen.evaluate((el) =>
        [el, ...el.querySelectorAll('*')]
          .filter((node) => node.clientWidth && node.scrollWidth > node.clientWidth + 1)
          .map((node) => node.className),
      )
      assert.deepEqual(overflow, [], key + ' at ' + width)
      assert((await screen.boundingBox()).height <= 800, key + ' exceeds the desktop frame')
      if (key === 'today') assert.equal(await page.locator('.agenda .job').count(), 8)
      if (key === 'table') {
        assert.deepEqual(await page.locator('th').allTextContents(), [
          'Application',
          'Stage',
          'Fit',
          'Next step',
          'When',
        ])
        assert.equal(await page.locator('tbody tr').count(), 8)
      }
      if (key === 'board') assert.equal(await page.locator('.card').count(), 8)
    }
    const rows = page.locator('[data-job]:visible')
    const summary = page.locator('summary')
    const filter = page.getByRole('combobox', { name: 'Submitted status' })
    const title = page.locator('.record .title')
    assert.equal(await rows.count(), 4)
    assert.equal(await summary.textContent(), 'Closed · 1')
    assert.equal(await title.textContent(), 'Arc & Vale')
    await summary.focus()
    await page.keyboard.press('Enter')
    assert.equal(await rows.count(), 5)
    await rows.last().click()
    assert.equal(await title.textContent(), 'Blue Fig')
    assert.equal(await page.getByText('Record follow-up').count(), 0)
    await summary.click()
    await page.locator('.record .title', { hasText: 'Arc & Vale' }).waitFor()
    assert.equal(await title.textContent(), 'Arc & Vale')
    await filter.selectOption('Applied')
    assert.equal(await rows.count(), 2)
    await filter.selectOption('Interviewing')
    assert.equal(await title.textContent(), 'Relay House')
    await filter.selectOption('Rejected')
    assert.equal(await rows.count(), 1)
    assert.equal(await title.textContent(), 'Blue Fig')
    assert.equal(await summary.count(), 0)
    await filter.selectOption('Withdrawn')
    assert.equal(await rows.count(), 0)
    assert.equal(await title.count(), 0)
    await page.getByRole('button', { name: 'Clear filters' }).click()
    assert.equal(await rows.count(), 4)
    assert.equal(await filter.evaluate((node) => node === document.activeElement), true)
  }
  assert.deepEqual(errors, [])
}
;(async () => {
  const browser = await launch()
  try {
    await verify(browser)
    console.log('Compact desktop examples passed offline at 1280 and 1440.')
  } finally {
    await browser.close()
  }
})()
