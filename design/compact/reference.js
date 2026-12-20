// Offline design examples. Only local fictional strings enter this markup.
const paths = {
  logo: '<path d="M1 22 6 2h5L6 22zm7 0 5-20h4a6 6 0 0 1 1.5 11.8L23 22h-6l-4-8-2 8Z" stroke="none" fill="currentColor"/><circle cx="16.5" cy="8" r="2.2" stroke="none" fill="#fffefa"/>',
  search: '<circle cx="10.5" cy="10.5" r="7"/><path d="m16 16 5 5"/>',
  down: 'm6.5 9.5 5.5 5.5 5.5-5.5',
  right: 'm9.5 6 6 6-6 6',
  plus: 'M12 4v16M4 12h16',
  edit: 'm4 20 1-5L17 3l4 4L9 19zM14 6l4 4',
  expand: 'M3 10V3h7m4 0h7v7M3 14v7h7m4 0h7v-7',
  external: 'M6 18 18 6M7 6h11v11',
  arrow: 'M3 12h17m-7-7 7 7-7 7',
  file: 'M5 2h9l5 5v15H5zM14 2v6h5M9 12h6m-6 4h5',
  download: 'M12 3v12m-5-5 5 5 5-5M4 16v5h16v-5',
  check: 'm4 12 5 5L20 6',
  cal: '<rect x="3" y="5" width="18" height="16" rx="3"/><path d="M7 3v4m10-4v4M4 10h16M7 15h3"/>',
  filter:
    '<path d="M3 7h5m4 0h9M3 17h9m4 0h5"/><circle cx="10" cy="7" r="2.3"/><circle cx="14" cy="17" r="2.3"/>',
  mail: '<rect x="2" y="5" width="20" height="14" rx="3"/><path d="m3 7 9 7 9-7"/>',
}
const icon = (n, w = 18) =>
  '<svg aria-hidden="true" width="' +
  w +
  '" height="' +
  w +
  '" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round">' +
  (paths[n].startsWith('<') ? paths[n] : '<path d="' + paths[n] + '"/>') +
  '</svg>'
const box = (cls, body) => '<div class="' + cls + '">' + body + '</div>'
const row = (cls, ...cells) => box('row ' + cls, cells.map((c) => '<span>' + c + '</span>').join(''))
const down = icon('down', 14),
  right = icon('right', 15),
  add = icon('plus', 17),
  edit = icon('edit', 16),
  ext = icon('external', 15),
  arrow = icon('arrow', 16)
const marks = [
  '<path d="M3 24 13 5h6L9 24zm12 0 6-12 6 12Z" fill="#fff"/>',
  '<path d="M15 26c0-13-15-12-12-17 3-4 11 2 12 11-5-16 8-22 7-13 0 5-7 6-7 18 2-10 14-15 12-8-1 4-8 3-12 9Z" fill="#346757"/>',
  '<path d="M4 15 15 4l11 11v10h-8v-8h-6v8H4Z" fill="#645e93"/>',
  '<path d="M3 24 15 3l11 21zm12-12-4 8h8z" fill="#32655f" fill-rule="evenodd"/>',
  '<path d="M5 4h12a6 6 0 0 1 3 11 6 6 0 0 1-3 11H5zM11 9v4h6V9zm0 9v4h6v-4z" fill="#415e97" fill-rule="evenodd"/>',
]
const mark = (i, co) =>
  i >= marks.length
    ? '<svg aria-hidden="true" width="36" height="36" viewBox="0 0 30 30"><rect width="30" height="30" rx="7.8" fill="#ebe6dc"/><text x="15" y="20" font-size="14" text-anchor="middle" fill="#554b3b" font-weight="600">' +
      co[0] +
      '</text></svg>'
    : '<svg aria-hidden="true" width="36" height="36" viewBox="0 0 30 30"><rect width="30" height="30" rx="7.8" fill="' +
      ['#354162', '#dce9df', '#e7e4f3', '#dcece8', '#dce6f8'][i] +
      '"/>' +
      marks[i] +
      '</svg>'

const status = (s) => '<span class="status ' + s + '"><em></em>' + s + '</span>'

const tools = row('tools', edit + 'Edit', 'Move ' + arrow, icon('expand', 18))
const tabs = row('tabs', 'Overview', 'Description', 'Fit', 'Gaps', 'Notes', 'Activity')
const note = box('note', row('section', 'Latest note', add + 'Note') + box('muted', 'No notes yet.'))
const ev = (date, title, extra = '') =>
  box(
    'entry',
    '<time>' +
      date +
      '</time>' +
      box('event', '<strong>' + title + '</strong>' + (extra ? box('muted', extra) : '')),
  )

const filter = row('filter', icon('search', 17) + 'Filter', 'Company, role or person', icon('filter', 17))
const sent = [
  {
    id: 0,
    co: 'Arc &amp; Vale',
    role: 'Infrastructure Engineer',
    state: 'Applied',
    person: 'Alex Dale',
    who: 'Recruiter',
    next: 'Follow-up due',
    track: 'Platform',
  },
  {
    id: 1,
    co: 'Saltbush',
    role: 'Backend Engineer',
    state: 'Applied',
    person: 'Jo Ellis',
    who: 'Talent partner',
    next: 'Follow-up due',
    track: 'SWE',
  },
  {
    id: 2,
    co: 'Relay House',
    role: 'Platform Engineer',
    state: 'Interviewing',
    person: 'Sam Lake',
    who: 'Engineering lead',
    next: '15 Dec · 10am',
    track: 'Platform',
  },
  {
    id: 3,
    co: 'Delta Loom',
    role: 'Go Engineer',
    state: 'Offer',
    person: 'Rae Bell',
    who: 'Hiring manager',
    next: 'Decide 17 Dec',
    track: 'SWE',
  },
  { id: 4, co: 'Blue Fig', role: 'Systems Engineer', state: 'Rejected', next: '30 Nov', track: 'Platform' },
]
const closed = (job) => ['Rejected', 'Withdrawn'].includes(job.state)
function masthead(current) {
  const nav = ['Today', 'Leads', 'Drafts', 'Submitted', 'Pipeline']
    .map(
      (name) =>
        '<span' +
        (name === current ? ' class="current"' : '') +
        '>' +
        name +
        (name === 'Today' ? ' <b>8</b>' : '') +
        '</span>',
    )
    .join('')
  return box(
    'header',
    box('brand', icon('logo', 31) + 'Rolecall') +
      box('row nav', nav) +
      row('other', icon('search', 19) + 'Search all', 'More ' + down),
  )
}
function jobRow(job, selected, interactive = false) {
  const { id, co, role, state, person, next } = job
  const contents =
    mark(id, co) +
    box(
      'jobtext',
      row('company', co, status(state)) + box('position', role) + row('meta', person || '', next),
    )
  const cls = 'job' + (selected ? ' on' : '')
  return interactive
    ? '<button class="' +
        cls +
        '" data-job="' +
        id +
        '" aria-pressed="' +
        selected +
        '">' +
        contents +
        '</button>'
    : box(cls, contents)
}
function record(job) {
  if (!job) return box('record', box('empty', 'Choose a different status to see applications.'))
  const { co, role, state, person, who, track } = job
  const initials = person
    ?.split(' ')
    .map((p) => p[0])
    .join('')
  const timing =
    {
      Interviewing: 'Interview · 15 Dec, 10am',
      Offer: 'Decision · 17 Dec',
      Rejected: 'Rejected 30 Nov 2026',
    }[state] || 'Applied 12 Nov 2026'
  const act =
    { Interviewing: 'Prepare for interview ' + arrow, Offer: edit + 'Edit next step' }[state] ||
    icon('check', 17) + 'Record follow-up'
  const date = icon('cal', 17) + timing + (['Interviewing', 'Offer'].includes(state) ? edit : '')
  const facts = closed(job)
    ? row('facts past', date)
    : row(
        'facts',
        date,
        '<b class="avatar">' + initials + '</b>' + person + ' <i>·</i> ' + who + ' ' + edit,
        act,
      )
  const info = box(
    'details',
    box('bar', row('headline', status(state), track) + tools) +
      box('title', co) +
      row('role', role, 'Job ad ' + ext) +
      facts,
  )
  const prior = {
    Offer: ev('30 Nov', 'Received offer') + ev('24 Nov', 'Moved to Interviewing'),
    Interviewing: ev('27 Nov', 'Moved to Interviewing'),
    Rejected: ev('30 Nov', 'Rejected'),
  }
  const events =
    (prior[state] || '') +
    ev('12 Nov', 'Submitted files', co + ' resume.pdf<br>' + co + ' cover letter.pdf') +
    ev('12 Nov', 'Applied')
  const history = box(
    'history',
    row('section', 'Recent activity', 'Full history ' + arrow) + box('entries', events),
  )
  const files = box(
    'files',
    row('section', 'Submitted files', 'Read only') +
      box('muted', 'Sent 12 Nov 2026') +
      ['Resume', 'Cover letter']
        .map((s, i) => row('filename', icon(i ? 'mail' : 'file', 19) + s, 'Read', icon('download', 17)))
        .join('') +
      row('fold', right + 'Working files', 'Same as submitted') +
      row('fold', right + 'Markdown files'),
  )

  return box('record', info + tabs + box('columns', box('main', history + note) + files))
}

function submitted() {
  const choices = ['All statuses', 'Applied', 'Interviewing', 'Offer', 'Accepted', 'Rejected', 'Withdrawn']
  const select =
    '<label class="status-filter"><select aria-label="Submitted status">' +
    choices.map((s) => '<option>' + s + '</option>').join('') +
    '</select>' +
    down +
    '</label>'
  const totals =
    sent.length +
    ' sent &nbsp;·&nbsp; ' +
    sent.filter((j) => !closed(j)).length +
    ' active &nbsp;·&nbsp; ' +
    sent.filter(closed).length +
    ' closed'
  const head = box(
    'qhead',
    box('day', 'Submitted') +
      box('date', totals) +
      filter +
      row('sort', select, 'All tracks ' + down, 'Next step ' + down),
  )
  return box('workspace', box('queue', head + box('items', '') + box('row foot', '')) + box('record', ''))
}

function wireSubmitted(main) {
  const select = main.querySelector('select')
  const items = main.querySelector('.items')
  const foot = main.querySelector('.foot')
  function choose(job) {
    items.querySelectorAll('button[data-job]').forEach((button) => {
      const on = Number(button.dataset.job) === job?.id
      button.classList.toggle('on', on)
      button.setAttribute('aria-pressed', String(on))
    })
    main.querySelector('.record').outerHTML = record(job)
  }
  function update() {
    const all = select.selectedIndex === 0
    const matches = sent.filter((j) => all || j.state === select.value)
    const visible = matches.filter((j) => !all || !closed(j))
    const history = matches.filter((j) => all && closed(j))
    const rows = (jobs) => jobs.map((job) => jobRow(job, false, true)).join('')
    items.innerHTML = rows(visible)
    if (history.length) {
      items.insertAdjacentHTML(
        'beforeend',
        '<details><summary class="break">' +
          right +
          'Closed · ' +
          history.length +
          '</summary>' +
          rows(history) +
          '</details>',
      )
      const disclosure = items.querySelector('details')
      disclosure.ontoggle = () => {
        if (!disclosure.open && disclosure.querySelector('.on')) choose(visible[0])
      }
    }
    if (!matches.length) {
      items.innerHTML = box('empty', 'No applications match this status.<button>Clear filters</button>')
      items.querySelector('button').onclick = () => {
        select.selectedIndex = 0
        update()
        select.focus()
      }
    }
    foot.innerHTML =
      '<span>' +
      (all ? '' : matches.length + ' of ') +
      sent.length +
      ' applications</span><span>Select</span>'
    items.querySelectorAll('[data-job]').forEach((button) => {
      button.onclick = () => choose(sent.find((j) => j.id === Number(button.dataset.job)))
    })
    choose(visible[0])
  }
  select.onchange = update
  update()
}

const comparisons = [
  { ...sent[0], fit: 'Good', task: 'Follow up with Alex Dale', when: 'Due now' },
  { ...sent[2], state: 'Interview', fit: 'Strong', task: 'Interview with Sam Lake', when: '15 Dec · 10am' },
  {
    id: 5,
    co: 'Lumen Ferry',
    role: 'Cloud Engineer',
    state: 'Lead',
    fit: 'Strong',
    task: 'Review opportunity',
    when: 'Closes 15 Dec',
  },
  {
    id: 6,
    co: 'Northline',
    role: 'Senior Platform Engineer',
    state: 'Preparing',
    fit: 'Strong',
    task: 'Attach cover letter',
    when: 'Closes 16 Dec',
  },
  {
    id: 7,
    co: 'Tidal Grid',
    role: 'Site Reliability Engineer',
    state: 'Preparing',
    fit: 'Good',
    task: 'Attach both files',
    when: 'Closes 22 Dec',
  },
  {
    id: 8,
    co: 'Morrow Maps',
    role: 'Geospatial Software Engineer',
    state: 'Lead',
    fit: 'Good',
    task: 'Review opportunity',
    when: 'Closes 23 Dec',
  },
  {
    id: 9,
    co: 'Inkstone',
    role: 'Staff Software Engineer, Data Infrastructure',
    state: 'Preparing',
    fit: 'Marginal',
    task: 'Attach both files',
    when: 'Closes 5 Jan',
  },
  {
    id: 10,
    co: 'Signal Orchard',
    role: 'Developer Experience Engineer',
    state: 'Lead',
    fit: 'Unrated',
    task: 'Review opportunity',
    when: 'No deadline',
  },
]
function today() {
  const head = box(
    'qhead',
    box('day', 'Today') +
      box('date', 'Monday, 14 December 2026') +
      filter +
      row('sort', 'All tasks ' + down, 'All tracks ' + down, 'Due first ' + down),
  )
  const groups =
    box('break', 'Follow-ups due · 2') +
    jobRow(sent[0], true) +
    jobRow(sent[1]) +
    box('break', 'Tomorrow · 2') +
    jobRow({ ...comparisons[2], person: 'Review opportunity', next: 'Closes 15 Dec' }) +
    jobRow(sent[2]) +
    box('break', 'Later this week · 4') +
    jobRow({ ...comparisons[3], person: 'Attach cover letter', next: 'Closes 16 Dec' }) +
    jobRow(sent[3]) +
    jobRow({
      id: 11,
      co: 'Stillwater',
      role: 'Developer',
      state: 'Lead',
      person: 'Review opportunity',
      next: 'Closes 18 Dec',
    }) +
    jobRow({
      id: 12,
      co: 'Cedar Bay',
      role: 'Web Engineer',
      state: 'Draft',
      person: 'Attach resume',
      next: 'Closes 19 Dec',
    }) +
    box('break', right + 'Expired deadlines · 1')
  return box(
    'workspace',
    box('queue', head + box('items agenda', groups) + row('foot', '8 tasks', 'Select')) + record(sent[0]),
  )
}
function pipeline(board) {
  const toggle = box(
    'row switch',
    ['Table', 'Board']
      .map(
        (v) => '<span class="' + (v === (board ? 'Board' : 'Table') ? 'current' : '') + '">' + v + '</span>',
      )
      .join(''),
  )
  const header = box('overline', box('day', 'Pipeline') + toggle)
  const actions = box(
    'actions',
    filter +
      row('scope', 'Active ' + down, 'Platform ' + down, 'Next step ' + down) +
      row('end', '8 applications', board ? 'Select' : icon('filter', 17) + 'Columns'),
  )
  const name = (j) =>
    box(
      'pipeline-name',
      mark(j.id, j.co) +
        box('identity', '<strong>' + j.co + '</strong>' + box('position', j.role)) +
        (board ? '<span>···</span>' : ''),
    )
  const when = (j) => box('when' + (j.when === 'Due now' ? ' due' : ''), j.when)
  const lanes = ['Lead', 'Preparing', 'Applied', 'Interview'].map((stage) => {
    const members = comparisons.filter((j) => j.state === stage)
    return box(
      'lane',
      box('lane-head', status(stage) + '<span>' + members.length + '</span>') +
        members.map((j) => box('card', name(j) + box('meta', j.task) + when(j))).join(''),
    )
  })
  const headings = ['Application', 'Stage', 'Fit', 'Next step', 'When']
    .map((h) => '<th scope="col">' + h + '</th>')
    .join('')
  const rows = comparisons
    .map(
      (j) =>
        '<tr>' +
        [name(j), status(j.state), j.fit, j.task, when(j)].map((value) => '<td>' + value + '</td>').join('') +
        '</tr>',
    )
    .join('')
  return box(
    'record full',
    header +
      actions +
      (board
        ? box('board', lanes.join(''))
        : '<table><thead><tr>' + headings + '</tr></thead><tbody>' + rows + '</tbody></table>'),
  )
}
function components() {
  const section = (name, body) => '<section><h2>' + name + '</h2>' + body + '</section>'
  const colors = ['canvas', 'paper', 'ink', 'quiet', 'action', 'selection']
    .map((name) => '<div><i style="background:var(--' + name + ')"></i>' + name + '</div>')
    .join('')
  const stages = [
    'Lead',
    'Shortlisted',
    'Preparing',
    'Ready',
    'Applied',
    'Interviewing',
    'Offer',
    'Accepted',
    'Rejected',
    'Withdrawn',
  ]
    .map(status)
    .join('')
  const action = (state, label) => box(state, row('facts', label))
  return box(
    'record full',
    box('day', 'Components') +
      box(
        'specimens',
        section(
          'Type',
          box('title', 'Arc &amp; Vale') +
            box('role', 'Infrastructure Engineer') +
            box('muted', 'Applied 12 Nov 2026'),
        ) +
          section(
            'Surfaces and signals',
            box('swatches', colors) +
              box('muted', 'Cobalt marks actions. Yellow and a notch identify the open record.'),
          ) +
          section('Queue', jobRow(sent[0], true) + jobRow(sent[1])) +
          section(
            'Status',
            box('states', stages) +
              box('states headline', status('Applied') + status('Interviewing') + status('Offer')),
          ) +
          section(
            'Record navigation',
            tabs + box('muted', 'Keep the active tab underlined. Let the record title wrap.'),
          ) +
          section(
            'Actions and feedback',
            box(
              'states',
              action('', icon('check', 17) + 'Record follow-up') +
                action('focus', 'Retry') +
                action('disabled', 'Saving…'),
            ) + box('failure', 'Couldn’t save the follow-up. Your changes are still here.'),
          ),
      ),
  )
}
const examples = {
  submitted: ['Submitted', submitted],
  today: ['Today', today],
  table: ['Pipeline', () => pipeline(false)],
  board: ['Pipeline', () => pipeline(true)],
  components: ['', components],
}
function showExample() {
  const key = location.hash.slice(1)
  const example = Object.hasOwn(examples, key) ? key : 'submitted'
  const [active, draw] = examples[example]
  document.querySelectorAll('.viewer a').forEach((link) => {
    if (link.hash === '#' + example) link.setAttribute('aria-current', 'page')
    else link.removeAttribute('aria-current')
  })
  const main = document.querySelector('main')
  main.innerHTML = box('screen', masthead(active) + draw())
  main.scrollLeft = 0
  if (example === 'submitted') wireSubmitted(main)
}
window.addEventListener('hashchange', showExample)
showExample()
