// Use only a disposable copy of the example Workspace. The follow-up test writes and undoes a change.
const fs = require('node:fs'),
  path = require('node:path'),
  engine = require('../engine.cjs')
const mode = process.argv[2] || 'example'
const root = process.env.ROLECALL_SHOTS
if (!root || !process.env.ROLECALL_APP_URL || !['example', 'empty'].includes(mode))
  throw Error('Supply ROLECALL_SHOTS and ROLECALL_APP_URL for a disposable example or empty Workspace.')
fs.mkdirSync(root, { recursive: true })
const frames = {}
;(async () => {
  const b = await engine.launch()
  try {
    const p = await b.newPage({
      viewport: { width: 1440, height: 900 },
      colorScheme: 'light',
      reducedMotion: 'reduce',
    })
    p.setDefaultTimeout(6000)
    await p.goto(process.env.ROLECALL_APP_URL)
    await p.waitForURL(/\/today/)
    const base = p.url().split('/today')[0],
      wait = (n = 160) => p.waitForTimeout(n),
      l = (s) => p.locator(s),
      click = async (s) => {
        await l(s).first().click()
        await wait()
      },
      go = async (s) => {
        await p.goto(base + '/' + s)
        await wait()
      },
      esc = async () => {
        await p.keyboard.press('Escape')
        await wait()
      }
    async function snap(key, label, route) {
      await p.mouse.move(1, 1)
      await wait(90)
      const data = await p.evaluate(() => {
        const rects = {}
        for (const e of document.querySelectorAll('body *')) {
          if (
            !e.checkVisibility() ||
            !e.getClientRects().length ||
            e.matches('svg *,script,style,.visually-hidden') ||
            e.closest('.visually-hidden')
          )
            continue
          const r = e.getBoundingClientRect()
          let x = Math.max(r.left, 0),
            y = Math.max(r.top, 0),
            a = Math.min(r.right, innerWidth),
            b = Math.min(r.bottom, innerHeight)
          for (let u = e.parentElement; u; u = u.parentElement) {
            if (u.matches('dialog')) break
            const c = getComputedStyle(u),
              q = u.getBoundingClientRect()
            if (['auto', 'scroll', 'hidden'].includes(c.overflowX)) {
              x = Math.max(q.left, x)
              a = Math.min(q.right, a)
            }
            if (['auto', 'scroll', 'hidden'].includes(c.overflowY)) {
              y = Math.max(q.top, y)
              b = Math.min(q.bottom, b)
            }
          }
          if (a - x < 3 || b - y < 3) continue
          let sels = [...e.classList].map((t) => '.' + t)
          if (e.id) sels.unshift('#' + e.id)
          const tag = e.localName
          if (['fieldset', 'h1'].includes(tag)) sels.push(tag)
          for (const att of ['data-clear-filters', 'data-attach-target'])
            if (e.hasAttribute(att)) sels.push('[' + att + ']')
          for (const sel of sels) {
            if (!rects[sel]) rects[sel] = []
            rects[sel].push([x, y, a - x, b - y].map(Math.round))
          }
        }
        return { width: innerWidth, height: innerHeight, rects }
      })
      await p.screenshot({ path: path.join(root, key + '.png') })
      frames[key] = { label, route, ...data }
      console.log(key)
    }
    if (mode === 'empty') {
      await go('today')
      await snap('first', 'First visit', 'today')
      await click('.setup-summary summary:visible')
      await snap('setup', 'Optional setup', 'today')
      await go('profile')
      await snap('absent', 'New profile', 'profile')
      await go('stats')
      await snap('none', 'No applications', 'stats')
    } else {
      const tab = async (item, route = 'leads') => {
        await click('#tab-' + item)
        await snap(item, item === 'jd' ? 'Job description' : item[0].toUpperCase() + item.slice(1), route)
      }
      await go('today')
      await snap('today', 'Today', 'today')
      await click('.masthead-more')
      await snap('more', 'More menu', 'today')
      await esc()
      await click('#expired summary')
      await snap('expired', 'Expired deadlines', 'today')
      await click('#more-today summary')
      await l('#rows').evaluate((e) => (e.scrollTop = e.scrollHeight))
      await snap('quieter', 'More from Today', 'today')
      await go('today')
      await click('.queue-add button')
      await snap('add', 'Add a lead', 'today')
      await l('#add-company').fill('Demo Estuary')
      await l('#add-title').fill('Test Engineer')
      await l('#add-closes').fill('31 Feb')
      await wait(350)
      await click('.add-form .button-primary')
      await snap('invalid', 'Invalid closing date', 'today')
      await esc()
      await snap('discard', 'Discard decision', 'today')
      await go('today')
      await l('#q').fill('Acacia')
      await wait(440)
      await snap('zero', 'No results', 'today')
      await go('today')
      let fail = true
      await p.route('**/move/followed-up', async (r) => {
        if (fail) {
          await wait(1100)
          await r.fulfill({
            status: 503,
            contentType: 'text/plain',
            body: 'The workspace is busy. Try again.',
          })
        } else await r.continue()
      })
      await click('#record-followed-up')
      await snap('pending', 'Recording a follow-up', 'today')
      await l('.follow-up-error').filter({ hasText: 'busy' }).waitFor()
      await snap('retry', 'Follow-up error', 'today')
      fail = false
      await click('#record-followed-up')
      await l('#feedback button').waitFor()
      await snap('undo', 'Saved with Undo', 'today')
      await click('#feedback button')
      await wait(350)
      await go('leads')
      await snap('leads', 'Leads', 'leads')
      await click('#ad-facts')
      await snap('facts', 'Ad details', 'leads')
      await esc()
      await click('#record-review')
      await snap('jd', 'Job description', 'leads')
      await click('#record-start-draft')
      await snap('move', 'Move application', 'leads')
      await esc()
      await tab('fit')
      await tab('notes')
      await click('#add-note')
      await snap('note', 'Write a note', 'leads')
      await esc()
      await tab('interviews')
      await click('#application-events summary')
      await snap('event', 'Schedule an event', 'leads')
      await go('drafts')
      await snap('drafts', 'Drafts', 'drafts')
      await click('#record-applied')
      await snap('applied', 'Confirm submission', 'drafts')
      await esc()
      await l('.queue-row').filter({ hasText: 'Bluegum' }).first().click()
      await wait()
      await snap('missing', 'Missing resume', 'drafts')
      await click('#agenda')
      await snap('agenda', 'Day agenda', 'drafts')
      await esc()
      await click('#edit-record')
      await snap('edit', 'Edit application', 'drafts')
      await esc()
      await click('#bulk-start')
      await l('.queue-pick').first().check()
      await snap('bulk', 'Select applications', 'drafts')
      await click('[data-bulk-move]')
      await snap('batch', 'Batch preview', 'drafts')
      await l('#bulk-to').selectOption({ label: 'Applied' })
      await wait(240)
      await snap('batchConfirm', 'Batch confirmation', 'drafts')
      await go('today')
      await tab('activity', 'today')
      await click('#markdown-files summary')
      await l('#all-files').scrollIntoViewIfNeeded()
      await snap('md', 'Working files', 'today')
      await click('#all-files')
      await snap('inventory', 'Files and inputs', 'today')
      await go('search')
      await l('#q').fill('Priya')
      await wait(440)
      await snap('search', 'Search all', 'search')
      await go('submitted')
      await snap('submitted', 'Submitted', 'submitted')
      await click('#closed summary')
      await l('#rows').evaluate(e => { e.scrollTop = e.scrollHeight })
      await snap('closed', 'Closed applications', 'submitted')
      await go('pipeline?layout=table')
      await snap('pipeline', 'Pipeline table', 'pipeline')
      await click('#pipeline-columns summary')
      await snap('columns', 'Optional columns', 'pipeline')
      await go('pipeline?layout=board')
      await snap('board', 'Pipeline board', 'pipeline')
      await click('.pipeline-card summary')
      await snap('stages', 'Board actions', 'pipeline')
      await go('stats')
      await snap('stats', 'Stats', 'stats')
      await l('.scroll').evaluate((e) => (e.scrollTop = e.scrollHeight))
      await snap('totals', 'Closure and insights', 'stats')
      await go('profile')
      await snap('profile', 'Profile', 'profile')
      await click('#profile-main button[aria-label]')
      await snap('contact', 'Edit contact', 'profile')
      for (const [view, title] of Object.entries({
        onboarding: 'Profile setup',
        evidence: 'Professional evidence',
        answers: 'Reusable answers',
        private: 'Private context',
        document: 'Profile history',
      })) {
        await go('profile?view=' + view)
        if (['evidence', 'private'].includes(view)) await click('.profile-history details summary')
        await snap(view, title, 'profile')
      }
      await go('settings')
      await snap('settings', 'Settings', 'settings')
      await click('#settings-main .fact button')
      await snap('theme', 'Edit theme', 'settings')
      for (const group of ['Search', 'Rules', 'Sources', 'Documents', 'Tracking', 'This machine', 'Export']) {
        await go('settings?group=' + encodeURIComponent(group))
        await snap('s' + group.replace(' ', ''), group, 'settings')
        if (group === 'Tracking') {
          await click('.settings-more summary')
          await snap('tracks', 'Track actions', 'settings')
        }
      }
      await go('settings/help')
      await snap('help', 'Help', 'settings/help')
      await l('.scroll').evaluate((e) => (e.scrollTop = e.scrollHeight))
      await snap('legend', 'Glyphs and meters', 'settings/help')
      await go('today')
      await l('.rail a').filter({ hasText: 'Harness handoff' }).click()
      await wait(300)
      await snap('handoff', 'Harness handoff', 'handoff')
      await p.emulateMedia({ colorScheme: 'dark' })
      await go('today')
      await snap('dark', 'Dark appearance', 'today')
      await p.setViewportSize({ width: 800, height: 640 })
      await p.emulateMedia({ colorScheme: 'light' })
      await go('today')
      await snap('narrow', 'Narrow list', 'today')
      await l('.queue-row').first().click()
      await wait()
      await snap('mobile', 'Narrow record', 'today')
      await go('profile')
      await click('#profile-directory summary')
      await snap('nav', 'Compact directory', 'profile')
      await p.setViewportSize({ width: 1440, height: 900 })

      await go('settings?group=This%20machine')
      await l('.scroll').evaluate((e) => (e.scrollTop = e.scrollHeight))
      await snap('restore', 'Restore a copy', 'settings')
      await go('today')
      await l('#record').evaluate((e) => (e.scrollTop = e.scrollHeight))
      await click('.people > summary')
      await l('.people[open]').waitFor()
      await l('.people').scrollIntoViewIfNeeded()
      await snap('people', 'People and links', 'today')
      await go('today')
      await click('#focus-record')
      await snap('focus', 'Record only', 'today')
      await go('drafts')
      await l('.queue-row').filter({ hasText: 'Bluegum' }).first().click()
      await wait()
      await click('#tab-gaps')
      await snap('gaps', 'Gaps', 'drafts')
      await click('#remove-cover-letter')
      await snap('remove', 'Remove attachment', 'drafts')
      await esc()
      await go('profile')
      await click('.profile-file button:has-text("Read")')
      await snap('cv', 'Read CV', 'profile')
      await esc()
      await go('pipeline?layout=table')
      await p.setViewportSize({ width: 640, height: 400 })
      await snap('short', 'Short window', 'pipeline')
    }
    fs.writeFileSync(path.join(root, mode + '.json'), JSON.stringify(frames))
  } finally {
    await b.close()
  }
})().catch((e) => {
  console.error(
    'Capture failed',
    e.name,
    e.stack
      .split('\n')
      .filter((x) => x.includes('capture.cjs:'))
      .slice(-2),
  )
  process.exitCode = 1
})
