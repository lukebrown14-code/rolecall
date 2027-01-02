// Pictures of the Leads summary, the AI pages and paging: node tools/options.cjs (PLAYWRIGHT=path, server on 4700)
const { chromium } = require(process.env.PLAYWRIGHT || 'playwright'), fs = require('fs'), path = require('path');
const URL0 = (process.env.BASE || 'http://127.0.0.1:4700') + '/design/approved/daybook/index.html', OUT = path.join(__dirname, '../screenshots/options');
const S = {
  'summary-1-in-the-row': ['#/leads', '[data-focus^="row-"] >> nth=1'],
  'ai-profile': ['#/profile/experience'], 'ai-settings': ['#/settings/ai'], 'ai-folded': ['?client=none#/profile'], 'pages': ['?scenario=heavy#/apps/all', '[data-focus="pg-next"]']
};
(async () => {
  fs.mkdirSync(OUT, { recursive: true }); const b = await chromium.launch(); let bad = 0;
  for (const [n, [q, click]] of Object.entries(S)) {
    const p = await b.newPage({ viewport: { width: 1440, height: 900 } }); p.on('pageerror', (e) => { bad++; console.log(n, e.message); });
    await p.goto(URL0 + q); await p.waitForSelector('body[data-booted]'); if (click) { await p.click(click); await p.mouse.move(0, 0); } await p.waitForTimeout(400);
    if (await p.locator('text=This screen could not be drawn').count()) { bad++; console.log(n, 'not drawn'); }
    await p.screenshot({ path: path.join(OUT, n + '.png') }); await p.close();
  }
  await b.close(); console.log(Object.keys(S).length + ' pictures, ' + bad + ' errors'); process.exit(bad ? 1 : 0);
})();
