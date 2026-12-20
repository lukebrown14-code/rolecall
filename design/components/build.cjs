// Package the example screenshots with the template sources for offline inspection.
const fs = require('node:fs')
const path = require('node:path')
const groups = require('./examples.cjs')
const root = path.resolve(__dirname, '../../internal/desktop/screens/templates')
const folder = process.env.ROLECALL_SHOTS
if (!folder) throw Error('Set ROLECALL_SHOTS to the catalogue capture folder')
const sources = {}
const templates = []
for (const file of fs.readdirSync(root, { recursive: true }).sort()) {
  if (!file.endsWith('.html')) continue
  const code = fs.readFileSync(path.join(root, file), 'utf8')
  sources[file] = code
  templates.push({ file, title: file, line: 1, group: 'Files' })
  for (const match of code.matchAll(/{{-?\s*define\s+"([^"]+)"/g)) {
    templates.push({
      file,
      title: match[1],
      line: code.slice(0, match.index).split('\n').length,
      group: 'Definitions',
    })
  }
}

templates.sort((a, b) => a.group.localeCompare(b.group) || a.title.localeCompare(b.title))
const frames = {}
for (const mode of ['example', 'empty']) {
  Object.assign(frames, JSON.parse(fs.readFileSync(path.join(folder, mode + '.json'), 'utf8')))
}
const entries = []
for (const [group, examples] of Object.entries(groups)) {
  for (const [key, selector, name, title, index = 0] of examples) {
    const box = frames[key]?.rects[selector]?.[index]
    const matches = templates.filter((t) => t.title === name)
    if (!box) throw Error('Missing visible example: ' + key + ' ' + selector + ' [' + index + ']')
    if (matches.length !== 1) throw Error('Expected one source for ' + name)
    entries.push({ ...matches[0], name, key, group, title, selector, box })
  }
}
for (const [key, frame] of Object.entries(frames)) {
  if (!entries.some((entry) => entry.key === key)) throw Error('Unused capture: ' + key)
  delete frame.rects
  frame.image = 'data:image/png;base64,' + fs.readFileSync(path.join(folder, key + '.png'), 'base64')
}
const data = JSON.stringify({ entries, templates, sources, frames }).replaceAll('<', '\\u003c')
const viewer = fs.readFileSync(path.join(__dirname, 'viewer.html'), 'utf8')
const output = path.join(folder, 'catalogue.html')
fs.writeFileSync(
  output,
  viewer.replace('<!--DATA-->', () => data),
)
console.log(entries.length, 'examples across', Object.keys(frames).length, 'screens in', output)
