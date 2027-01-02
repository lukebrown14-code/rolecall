/* Rolecall "Daybook" prototype: shared helpers. Classic scripts so the page works from disk. */
window.RC = window.RC || {};
(function (RC) {
  'use strict';

  RC.esc = function (v) {
    return String(v == null ? '' : v)
      .replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;')
      .replace(/"/g, '&quot;').replace(/'/g, '&#39;');
  };
  const esc = RC.esc;

  /* ---------- dates. Everything is a YYYY-MM-DD string in the Owner's time zone. ---------- */
  const DAY = 86400000;
  const MONTHS = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];
  const MONTHS_LONG = ['January', 'February', 'March', 'April', 'May', 'June', 'July', 'August', 'September', 'October', 'November', 'December'];
  const WEEKDAYS = ['Sun', 'Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat'];
  const WEEKDAYS_LONG = ['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday'];
  RC.MONTHS = MONTHS;

  const D = RC.date = {};
  D.parse = (s) => { const [y, m, d] = s.slice(0, 10).split('-').map(Number); return Date.UTC(y, m - 1, d); };
  D.iso = (ms) => new Date(ms).toISOString().slice(0, 10);
  D.add = (s, n) => D.iso(D.parse(s) + n * DAY);
  D.diff = (a, b) => Math.round((D.parse(a) - D.parse(b)) / DAY); // days from b to a
  D.wd = (s) => new Date(D.parse(s)).getUTCDay();
  D.dayNum = (s) => Number(s.slice(8, 10));
  D.month = (s) => MONTHS[Number(s.slice(5, 7)) - 1];
  D.short = (s) => { // 14 Dec, with the year only when it is not this one
    if (!s) return '';
    const y = s.slice(0, 4);
    return D.dayNum(s) + ' ' + D.month(s) + (y !== (RC.state ? RC.state.today.slice(0, 4) : y) ? ' ' + y : '');
  };
  D.withDay = (s) => s ? WEEKDAYS[D.wd(s)] + ' ' + D.short(s) : '';
  D.long = (s) => WEEKDAYS_LONG[D.wd(s)] + ' ' + D.dayNum(s) + ' ' + MONTHS_LONG[Number(s.slice(5, 7)) - 1];
  D.weekday = (s) => WEEKDAYS[D.wd(s)];
  D.relative = (s, today) => {
    today = today || RC.state.today;
    const n = D.diff(s, today);
    if (n === 0) return 'today';
    if (n === 1) return 'tomorrow';
    if (n === -1) return 'yesterday';
    if (n > 1) return 'in ' + n + ' days';
    return (-n) + ' days ago';
  };
  D.fromStamp = (at, tz) => { // UTC instant to the Owner's calendar day
    if (!at) return null;
    if (at.length <= 16 && !at.endsWith('Z')) return at.slice(0, 10);
    try {
      return new Intl.DateTimeFormat('en-CA', { timeZone: tz || 'Australia/Melbourne', year: 'numeric', month: '2-digit', day: '2-digit' }).format(new Date(at));
    } catch (e) { return at.slice(0, 10); }
  };

  /* Plain words to a date: today, tomorrow, fri, next friday, +7d, in 3 days, 30 nov, 2026-12-01. */
  D.fromWords = (text, today, past) => {
    let t = String(text || '').trim().toLowerCase().replace(/\s+/g, ' ');
    if (!t) return null;
    if (t === 'today') return today;
    if (t === 'tomorrow' || t === 'tmr') return D.add(today, 1);
    if (t === 'yesterday') return D.add(today, -1);
    let m = t.match(/^[-\u2212] ?(\d{1,3}) ?d(ays?)?$/) || t.match(/^(\d{1,3}) days? ago$/);
    if (m) return D.add(today, -Number(m[1]));
    m = t.match(/^\+ ?(\d{1,3}) ?d(ays?)?$/) || t.match(/^in (\d{1,3}) days?$/);
    if (m) return D.add(today, Number(m[1]));
    m = t.match(/^\+ ?(\d{1,2}) ?w(eeks?)?$/) || t.match(/^in (\d{1,2}) weeks?$/);
    if (m) return D.add(today, Number(m[1]) * 7);
    m = t.match(/^(next |last )?(sun|mon|tue|wed|thu|fri|sat)[a-z]*$/);
    if (m) {
      const want = ['sun', 'mon', 'tue', 'wed', 'thu', 'fri', 'sat'].indexOf(m[2]);
      const now = D.wd(today);
      if (m[1] === 'last ' || (past && !m[1])) return D.add(today, -(((now - want + 7) % 7) || 7)); // the one that has been
      if (m[1]) { // "next friday": the Friday of next week, not this one
        const monday = D.add(today, ((8 - now) % 7) || 7);
        return D.add(monday, (want + 6) % 7);
      }
      return D.add(today, ((want - now + 7) % 7) || 7);
    }
    if (/^\d{4}-\d{2}-\d{2}$/.test(t)) return D.iso(D.parse(t)) === t ? t : null;
    m = t.match(/^(\d{1,2}) ([a-z]{3,9})( \d{4})?$/) || null;
    let day, mon, year;
    if (m) { day = +m[1]; mon = m[2]; year = m[3]; }
    else {
      m = t.match(/^([a-z]{3,9}) (\d{1,2})( \d{4})?$/);
      if (m) { day = +m[2]; mon = m[1]; year = m[3]; }
    }
    if (mon) {
      const i = MONTHS.map((x) => x.toLowerCase()).indexOf(mon.slice(0, 3));
      if (i < 0 || day < 1 || day > 31) return null;
      let y = year ? Number(year) : Number(today.slice(0, 4));
      let out = D.iso(Date.UTC(y, i, day));
      if (past && !year && D.diff(out, today) > 60) out = D.iso(Date.UTC(y - 1, i, day));
      if (!past && !year && D.diff(out, today) < -60) out = D.iso(Date.UTC(y + 1, i, day));
      return D.dayNum(out) === day ? out : null;
    }
    return null;
  };
  /* "Next friday" means this week's to some people and next week's to others. Name the other one. */
  D.otherReading = (text, today) => {
    const m = String(text || '').trim().toLowerCase().match(/^next (sun|mon|tue|wed|thu|fri|sat)[a-z]*$/);
    if (!m) return null;
    const near = D.fromWords(m[1], today), far = D.fromWords('next ' + m[1], today);
    return near !== far ? near : null;
  };
  D.timeFromWords = (text) => {
    const t = String(text || '').trim().toLowerCase().replace(/\s/g, '');
    if (!t) return '';
    const m = t.match(/^(\d{1,2})(?:[:.](\d{2}))?(am|pm)?$/);
    if (!m) return null;
    let h = +m[1]; const min = m[2] ? +m[2] : 0;
    if (m[3] === 'pm' && h < 12) h += 12;
    if (m[3] === 'am' && h === 12) h = 0;
    if (h > 23 || min > 59) return null;
    return String(h).padStart(2, '0') + ':' + String(min).padStart(2, '0');
  };

  /* ---------- money ---------- */
  RC.pay = (a, brief) => {
    if (a.pay_min == null && a.pay_max == null) return '';
    const unit = a.pay_unit || 'year';
    const f = (n) => unit === 'year' ? Math.round(n / 1000) + 'k' : n.toLocaleString('en-AU');
    const lo = a.pay_min, hi = a.pay_max;
    const cur = !a.currency || a.currency === 'AUD' ? '$' : ({ NZD: 'NZ$', USD: 'US$', SGD: 'S$', GBP: '£', EUR: '€' })[a.currency] || a.currency + ' ';
    let body = cur + f(lo != null ? lo : hi) + (lo != null && hi != null && hi !== lo ? '\u2009–\u2009' + cur + f(hi) : ''); // thin spaces keep the dash clear of the figures
    if (brief && unit === 'year') return body;
    return body + (unit === 'year' ? ' a year' : unit === 'hour' ? ' an\u00a0hour' : ' a\u00a0' + unit);
  };

  /* A small number inside a sentence. */
  RC.word = (n) => n === 0 ? 'none' : n <= 10 ? WORDS[n].toLowerCase() : String(n);
  RC.times = (n) => n === 1 ? 'once' : n === 2 ? 'twice' : RC.word(n) + ' times';
  const WORDS = ['No', 'One', 'Two', 'Three', 'Four', 'Five', 'Six', 'Seven', 'Eight', 'Nine', 'Ten'];
  RC.count = (n, one, many) => (WORDS[n] || n) + ' ' + (n === 1 ? one : (many || one + 's'));
  RC.plural = (n, one, many) => n + ' ' + (n === 1 ? one : (many || one + 's'));

  /* ---------- small, safe Markdown renderer for notes, ads and documents ---------- */
  RC.md = function (src, opts) {
    opts = opts || {};
    const lines = String(src || '').split('\n');
    let out = '', list = null, table = null, para = false;
    const inline = (s) => esc(s)
      .replace(/\*\*([^*]+)\*\*/g, '<strong>$1</strong>')
      .replace(/(^|[\s(])\*([^*\s][^*]*)\*/g, '$1<em>$2</em>')
      .replace(/`([^`]+)`/g, '<code>$1</code>');
    const close = () => {
      if (list) { out += '</' + list + '>'; list = null; }
      if (table) { out += '</tbody></table>'; table = null; }
    };
    const base = opts.headingBase || 3;
    for (const raw of lines) {
      const line = raw.replace(/\s+$/, '');
      let m; const wasPara = para; para = false;
      if (!line.trim()) { close(); continue; }
      if ((m = line.match(/^(#{1,4})\s+(.*)$/))) {
        close();
        if (opts.skipTitle && m[1].length === 1) continue;
        const lv = Math.min(6, base + m[1].length - 1);
        out += '<h' + lv + '>' + inline(m[2]) + '</h' + lv + '>';
      } else if ((m = line.match(/^\s*[-*]\s+(.*)$/))) {
        if (list !== 'ul') { close(); out += '<ul>'; list = 'ul'; }
        out += '<li>' + inline(m[1]) + '</li>';
      } else if ((m = line.match(/^\s*\d+\.\s+(.*)$/))) {
        if (list !== 'ol') { close(); out += '<ol>'; list = 'ol'; }
        out += '<li>' + inline(m[1]) + '</li>';
      } else if (/^\|/.test(line)) {
        if (/^\|[\s:|-]+\|$/.test(line)) continue;
        const cells = line.split('|').slice(1, -1).map((c) => inline(c.trim()));
        if (!table) { close(); out += '<table><tbody>'; table = true; }
        out += '<tr>' + cells.map((c) => '<td>' + c + '</td>').join('') + '</tr>';
      } else if (list && /^\s+/.test(raw)) {
        out = out.replace(/<\/li>$/, ' ' + inline(line.trim()) + '</li>');
      } else {
        /* Lines that follow each other are one paragraph, as in any Markdown reader. */
        if (wasPara) out = out.replace(/<\/p>$/, ' ' + inline(line.trim()) + '</p>');
        else { close(); out += '<p>' + inline(line) + '</p>'; }
        para = !/ {2}$/.test(raw);
      }
    }
    close();
    return out;
  };

  /* ---------- icons: one 16px grid, 1.5 stroke, authored here ---------- */
  const P = {
    plus: 'M8 3v10M3 8h10',
    search: 'M7 12.2a5.2 5.2 0 1 0 0-10.4 5.2 5.2 0 0 0 0 10.4zM11 11l3 3',
    check: 'M3 8.5l3.2 3.2L13 4.8',
    x: 'M4 4l8 8M12 4l-8 8',
    undo: 'M6 3.5L2.8 6.7 6 9.9M2.8 6.7h6.7a3.7 3.7 0 0 1 0 7.4H6',
    arrow: 'M3 8h10M9 4l4 4-4 4',
    back: 'M13 8H3M7 4L3 8l4 4',
    chevron: 'M4 6l4 4 4-4',
    right: 'M6 4l4 4-4 4',
    up: 'M8 13V3M4 7l4-4 4 4',
    down: 'M8 3v10M4 9l4 4 4-4',
    edit: 'M3 13l.6-2.9 7.1-7.1a1.4 1.4 0 0 1 2 0l.3.3a1.4 1.4 0 0 1 0 2l-7.1 7.1zM9.6 4.2l2.2 2.2',
    file: 'M4 2h5l3 3v9H4zM9 2v3h3M6 8.5h4M6 11h4',
    copy: 'M5.5 5.5h8v8h-8zM10.5 3.5v-1h-8v8h1',
    download: 'M8 2.5v8M4.5 7.5L8 11l3.5-3.5M3 13.5h10',
    link: 'M9 3h4v4M13 3L7.5 8.5M12 9.5V13H3V4h3.5',
    clock: 'M8 14A6 6 0 1 0 8 2a6 6 0 0 0 0 12zM8 4.8V8l2.4 1.6',
    calendar: 'M2.5 3.5h11v10h-11zM2.5 6.5h11M5.5 2v3M10.5 2v3',
    pin: 'M8 14s4.5-4.2 4.5-7.5a4.5 4.5 0 0 0-9 0C3.5 9.8 8 14 8 14zM8 8a1.5 1.5 0 1 0 0-3 1.5 1.5 0 0 0 0 3z',
    person: 'M8 8a2.8 2.8 0 1 0 0-5.6A2.8 2.8 0 0 0 8 8zM2.8 14c.6-2.8 2.6-4.2 5.2-4.2s4.6 1.4 5.2 4.2',
    note: 'M3 2.5h10v11H3zM5.5 5.5h5M5.5 8h5M5.5 10.5h3',
    today: 'M3 3h10v11H3zM3 6h10M6 1.8v2.4M10 1.8v2.4M6 9h4v2.5H6z',
    leads: 'M2.5 8.5l1.7-5h7.6l1.7 5v4.5h-11zM2.5 8.5h3.2l.8 1.7h3l.8-1.7h3.2',
    book: 'M3 3.2C4.8 2.4 6.6 2.6 8 3.6c1.4-1 3.2-1.2 5-.4v9.3c-1.8-.8-3.6-.6-5 .4-1.4-1-3.2-1.2-5-.4zM8 3.6v9.3',
    stats: 'M2.5 13.5h11M4.5 11V8M8 11V3.5M11.5 11V6',
    profile: 'M3 2.5h10v11H3zM8 8a1.7 1.7 0 1 0 0-3.4A1.7 1.7 0 0 0 8 8zM5 11.5c.5-1.3 1.6-2 3-2s2.5.7 3 2',
    settings: 'M2.5 4.5h6M11.5 4.5h2M2.5 11.5h2M7.5 11.5h6M10 6.2a1.7 1.7 0 1 0 0-3.4 1.7 1.7 0 0 0 0 3.4zM6 13.2a1.7 1.7 0 1 0 0-3.4 1.7 1.7 0 0 0 0 3.4z',
    help: 'M8 14A6 6 0 1 0 8 2a6 6 0 0 0 0 12zM6.2 6.2a1.9 1.9 0 0 1 3.7.6c0 1.3-1.9 1.5-1.9 2.8M8 11.6v.1',
    warn: 'M8 2.5L14.2 13.5H1.8zM8 6.5v3.2M8 11.6v.1',
    info: 'M8 14A6 6 0 1 0 8 2a6 6 0 0 0 0 12zM8 7.2V11M8 5v.1',
    lock: 'M4 7h8v6.5H4zM5.8 7V5a2.2 2.2 0 0 1 4.4 0v2',
    compare: 'M2.5 3h4.5v10H2.5zM9 3h4.5v10H9z',
    filter: 'M2.5 3.5h11L9.5 8.5v4L6.5 14V8.5z',
    dots: 'M3.5 8h.1M8 8h.1M12.5 8h.1',
    sun: 'M8 10.8a2.8 2.8 0 1 0 0-5.6 2.8 2.8 0 0 0 0 5.6zM8 1.5v1.6M8 12.9v1.6M1.5 8h1.6M12.9 8h1.6M3.4 3.4l1.1 1.1M11.5 11.5l1.1 1.1M3.4 12.6l1.1-1.1M11.5 4.5l1.1-1.1',
    refresh: 'M13 6.5A5.2 5.2 0 0 0 3.5 5M3 9.5A5.2 5.2 0 0 0 12.5 11M3.2 2.2V5h2.8M12.8 13.8V11H10'
  };
  RC.icon = (name, cls) => '<svg class="ic ' + (cls || '') + '" viewBox="0 0 16 16" aria-hidden="true" focusable="false"><path d="' + P[name] + '"/></svg>';

  /* The slanted cobalt mark, redrawn from the product's own. */
  RC.mark = () => '<svg class="mark" viewBox="0 0 40 32" aria-hidden="true" focusable="false"><path class="mark-bar" d="M2 30L10 2h7L9 30z"/><path class="mark-r" d="M13 30L21 2h9c6 0 9 3.400 8 8-.800 3.800-3.200 6.300-6.600 7.400L35 30h-8l-2.800-11.500h-2.500L18.500 30zM23.200 13h4.400c1.900 0 3.300-1.200 3.700-2.900.400-1.800-.600-2.900-2.600-2.900h-3.800z" fill-rule="evenodd"/></svg>';
  RC.sourceName = (s) => ({ linkedin: 'LinkedIn', greenhouse: 'Greenhouse', seek: 'SEEK', lever: 'Lever', ashby: 'Ashby', 'careers-page': 'Company careers page', 'recruiter-email': 'Recruiter email' }[String(s).toLowerCase()] || s);
})(window.RC);
