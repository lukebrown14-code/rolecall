"""Ad facts shared by the plugin scripts: pay, contract terms, likely duplicates, the
Search rules an ad breaks.

Mirrors the Go store (internal/store) so the Desktop app, MCP server and scripts agree:

- ``annual_aud`` turns a pay figure into an annual AUD estimate and flags a figure whose
  unit looks wrong ("$900-$1,100 an hour" is almost certainly a day rate).
- ``title_key`` / ``company_key`` / ``jd_hash`` and ``likely_duplicates`` find a role
  already saved under another URL or a slightly different title.
- ``read_terms`` reads pay, employment type, term, extension and sponsorship from ad text.
  It reports only what the text states; anything unclear stays empty.
- ``load_rules`` reads workspace.json ``search_rules`` with the Source registry's own
  rules; ``evaluate`` lists the Search rules an ad breaks and ``deciding`` picks the one
  that rules it out. The Sweep and ``meta.py create`` judge a new role with these.
"""

import hashlib
import json
import re
from dataclasses import dataclass, field
from datetime import date, datetime
from pathlib import Path
from typing import Optional
from urllib.parse import urlsplit

from workspace import load

ANNUAL = {"hour": 1976, "day": 230, "week": 52, "month": 12, "year": 1}
FX_AUD = {"AUD": 1.0, "USD": 1.55, "GBP": 1.95, "EUR": 1.65, "NZD": 0.92, "CAD": 1.12,
          "SGD": 1.15}
TITLE_NOISE = {"level", "the", "a", "an"}
MIN_JD_FOR_HASH = 200


# ------------------------------------------------------------------------ pay

def fx_table(workspace=None):
    """The AUD rates, with workspace.json ``pay_fx`` overriding or adding codes."""
    table = dict(FX_AUD)
    if workspace is not None:
        try:
            raw = json.loads((Path(workspace) / "workspace.json").read_text()).get("pay_fx")
        except (OSError, ValueError, AttributeError):
            raw = None
        if isinstance(raw, dict):
            for code, rate in raw.items():
                if isinstance(code, str) and isinstance(rate, (int, float)) and not isinstance(rate, bool) and rate > 0:
                    table[code.upper()] = float(rate)
    return table


def mislabel(pay_min, pay_max, unit):
    """Why a figure looks mislabelled, or ''."""
    if pay_min is None:
        return ""
    top = pay_max if pay_max is not None else pay_min
    if unit == "hour" and pay_min >= 300:
        return "looks like a day rate"
    if unit == "day" and pay_min >= 5000:
        return "looks like an annual figure"
    if unit == "year" and top < 1000:
        return "looks like an hourly or daily rate"
    return ""


def annual_aud(pay_min, pay_max, unit, currency, fx=None):
    """(low, high) annual AUD, or None when the unit or currency is unknown."""
    fx = fx or FX_AUD
    currency = (currency or "AUD").upper()  # no currency stated reads as AUD, as in Go
    if pay_min is None or unit not in ANNUAL or currency not in fx:
        return None
    rate = ANNUAL[unit] * fx[currency]
    high = pay_max if pay_max is not None else pay_min
    return pay_min * rate, high * rate


def pay_text(pay_min, pay_max, unit, currency, fx=None):
    """"~A$140k-170k/yr", with any mislabel warning, or ''."""
    est = annual_aud(pay_min, pay_max, unit, currency, fx)
    if est is None:
        return ""
    low, high = (round(v / 1000) for v in est)
    text = f"~A${low}k/yr" if low == high else f"~A${low}k–{high}k/yr"
    why = mislabel(pay_min, pay_max, unit)
    return f"{text} ({why})" if why else text


_MONEY = r"(?:(A|AU|US|NZ|C|S)?\$|(AUD|USD|NZD|GBP|EUR|CAD|SGD)\s*|£|€)\s*([0-9][0-9,]*(?:\.[0-9]+)?)\s*(k)?"
PAY_RE = re.compile(
    _MONEY + r"(?:\s*(?:-|–|—|to)\s*" + r"(?:(?:A|AU|US|NZ|C|S)?\$|£|€)?\s*([0-9][0-9,]*(?:\.[0-9]+)?)\s*(k)?)?"
    r"\s*(?:\+\s*super\s*)?(?:per|an|a|/|p\.?)?\s*(hour|hr|h|day|daily|d|week|wk|month|mth|year|yr|annum|a\.?|annual)?\b",
    re.I,
)
_UNIT = {"hour": "hour", "hr": "hour", "h": "hour", "day": "day", "daily": "day", "d": "day",
         "week": "week", "wk": "week", "month": "month", "mth": "month", "year": "year",
         "yr": "year", "annum": "year", "a": "year", "a.": "year", "annual": "year"}
_PREFIX_CCY = {"A": "AUD", "AU": "AUD", "US": "USD", "NZ": "NZD", "C": "CAD", "S": "SGD"}


def _amount(digits, thousands):
    value = float(digits.replace(",", ""))
    return value * 1000 if thousands else value


def read_pay(text, default_currency="AUD"):
    """{pay_min, pay_max, pay_unit, currency} from the first pay figure in text, or {}."""
    for m in PAY_RE.finditer(text or ""):
        prefix, code, low, low_k, high, high_k, unit = m.groups()
        pay_min = _amount(low, low_k)
        pay_max = _amount(high, high_k or low_k) if high else None
        if pay_min < 10:  # "$5 off", list numbering: not pay
            continue
        currency = (code or "").upper() or _PREFIX_CCY.get((prefix or "").upper())
        if not currency:
            currency = {"£": "GBP", "€": "EUR"}.get(m.group(0).strip()[:1], default_currency)
        unit = _UNIT.get((unit or "").lower().rstrip("."), "") or ("year" if pay_min >= 20000 else "")
        if not unit:
            continue
        out = {"pay_min": _number(pay_min), "pay_unit": unit, "currency": currency}
        if pay_max is not None and pay_max != pay_min:
            out["pay_max"] = _number(pay_max)
        return out
    return {}


def _number(value):
    return int(value) if float(value).is_integer() else round(value, 2)


# ---------------------------------------------------------------------- terms

TERM_RE = re.compile(r"\b(\d{1,2})[- ]?(?:\+\s*)?(month|mth|week)s?\b(?:[^.\n]{0,25}?)\b(contract|fixed[- ]term|term|engagement|assignment)", re.I)
EXTENSION_RE = re.compile(r"\b(possible|potential|likely|option(?:al)?|view) (?:of |to |for )?(?:an )?extension|extension (?:possible|likely|available)", re.I)
NO_EXTENSION_RE = re.compile(r"\bno (?:possibility of )?extension\b", re.I)
SPONSOR_NO_RE = re.compile(r"\b(no|not|unable to|cannot|can't|won't|will not)\b[^.\n]{0,30}\bsponsor", re.I)
SPONSOR_YES_RE = re.compile(r"\b(visa sponsorship (?:is )?(?:available|offered|provided)|we (?:can|will) sponsor|sponsorship available)\b", re.I)


def read_terms(text):
    """Employment type, term_months, extension and sponsorship the ad states, as strings."""
    text = text or ""
    out = {}
    m = TERM_RE.search(text)
    if m:
        n = int(m.group(1))
        months = max(1, round(n / 4.33)) if m.group(2).lower().startswith("week") else n
        out["term_months"] = str(months)
        out["employment_type"] = "fixed-term" if "fixed" in m.group(3).lower() else "contract"
    elif re.search(r"\bcontract(?:or)?\b", text, re.I) and not re.search(r"\bpermanent\b", text, re.I):
        out["employment_type"] = "contract"
    elif re.search(r"\bpermanent\b", text, re.I):
        out["employment_type"] = "permanent"
    elif re.search(r"\bcasual\b", text, re.I):
        out["employment_type"] = "casual"
    if NO_EXTENSION_RE.search(text):
        out["extension"] = "no"
    elif EXTENSION_RE.search(text):
        out["extension"] = "possible"
    if SPONSOR_NO_RE.search(text):
        out["sponsorship"] = "not-offered"
    elif SPONSOR_YES_RE.search(text):
        out["sponsorship"] = "offered"
    return out


# ----------------------------------------------------------------- duplicates

def title_key(title):
    """A title with case, punctuation, a trailing (…) and filler words removed."""
    text = re.sub(r"\s*\([^)]*\)\s*$", "", title or "").lower()
    words = re.sub(r"[^a-z0-9]+", " ", text).split()
    return " ".join(w for w in words if w not in TITLE_NOISE)


def company_key(company):
    text = re.sub(r"\b(pty|ltd|limited|inc|group|australia)\b", " ", (company or "").lower())
    return " ".join(re.sub(r"[^a-z0-9]+", " ", text).split())


def jd_hash(text):
    """sha256 of the ad text, lower-cased with whitespace collapsed; '' when too short."""
    norm = " ".join((text or "").lower().split())
    if len(norm) < MIN_JD_FOR_HASH:
        return ""
    return hashlib.sha256(norm.encode("utf-8")).hexdigest()


def _employer(company, recruiter):
    """(company key, recruiter key); the recruiter stands in for a missing company."""
    rec = company_key(recruiter)
    return (company_key(company) or rec, rec)


def same_employer(a, b):
    """The same company, or one side's company is the other's recruiter (an agency
    posting under its own name). Two employers sharing only a recruiter are not the same.
    Mirrors sameEmployer in the Go store."""
    if not a[0] or not b[0]:
        return False
    return a[0] == b[0] or a[0] == b[1] or a[1] == b[0]


# Ad text shorter than this is a blurb, not the ad: assess-fit asks for the full text first.
BLURB_CHARS = 600


# ----------------------------------------------------------------- ad URLs
# SCHEMA.md "Likely duplicate"; fixtures/conformance.json holds these and the Go store to it.

# Query parameters that say how the Owner arrived, never which ad it is.
TRACKING_PARAMS = {
    "gclid", "fbclid", "msclkid", "mc_cid", "mc_eid", "trk", "trackingid", "refid",
    "gh_src", "lever-source", "lever-origin",
}
# Query parameters that name one ad, even on a page whose path says search.
AD_ID_PARAMS = {
    "jobid", "job_id", "gh_jid", "currentjobid", "jk", "vjk", "jid", "id", "reqid",
    "req_id", "requisitionid", "adid", "advertid",
}
SEARCH_SEGMENTS = {"search", "search-results", "jobsearch", "job-search", "search-jobs"}
SEARCH_PARAMS = {"q", "query", "keyword", "keywords", "locationsearch", "searchterm", "what", "where"}
LIST_SEGMENTS = {"jobs", "careers", "vacancies", "positions"}
LIST_PARAMS = {"location", "department", "team", "page", "search"}
# A last path segment that holds an ad's number or UUID.
AD_NUMBER = re.compile(r"[0-9]{4,}|[0-9a-f]{8}-[0-9a-f]{4}-")


def _web_parts(url):
    try:
        parts = urlsplit((url or "").strip())
    except ValueError:
        return None
    if parts.scheme.lower() not in ("http", "https") or not parts.netloc:
        return None
    return parts


def _query(parts):
    """(lower-cased name, the pair as written) of each query parameter."""
    return [(pair.split("=", 1)[0].lower(), pair) for pair in parts.query.split("&") if pair]


def url_key(url):
    """An ad URL as two are compared: no scheme, ``www.``, trailing slash, tracking
    parameter or plain anchor, the other parameters sorted. '' for no web address."""
    parts = _web_parts(url)
    if parts is None:
        return ""
    host = parts.netloc.rsplit("@", 1)[-1].lower()
    host = host[4:] if host.startswith("www.") else host
    query = sorted(
        pair for name, pair in _query(parts)
        if name not in TRACKING_PARAMS and not name.startswith("utm_")
    )
    key = host + parts.path.rstrip("/")
    if query:
        key += "?" + "&".join(query)
    if "/" in parts.fragment:  # a single-page site's route names the ad
        key += "#" + parts.fragment
    return key


SEARCH_URL_WARNING = (
    "the url looks like a page of search results, not one ad: set url to the ad's own page"
)


def is_search_url(url):
    """True when the URL looks like a page of search results rather than one ad."""
    parts = _web_parts(url)
    if parts is None or "/" in parts.fragment:
        return False
    names = {name for name, _ in _query(parts)}
    segments = [segment for segment in parts.path.lower().split("/") if segment]
    last = segments[-1] if segments else ""
    if names & AD_ID_PARAMS or AD_NUMBER.search(last):
        return False
    if SEARCH_SEGMENTS & set(segments) or names & SEARCH_PARAMS:
        return True
    return last in LIST_SEGMENTS and bool(names & LIST_PARAMS)


def likely_duplicates(apps, company, title, jd_text="", recruiter="", url=""):
    """Saved Applications that are probably the same role, with why each matched."""
    # A search page is shared by many roles, so it says nothing about which one this is.
    address = "" if is_search_url(url) else url_key(url)
    wanted_title = title_key(title)
    wanted = _employer(company, recruiter)
    digest = jd_hash(jd_text)
    out = []
    for app in apps:
        if getattr(app, "malformed", None):
            continue
        reasons = []
        if address and url_key(getattr(app, "url", "")) == address:
            reasons.append("same ad URL")
        if wanted_title and title_key(app.title) == wanted_title and same_employer(
                wanted, _employer(app.company, getattr(app, "recruiter", ""))):
            reasons.append("same employer and title")
        if digest:
            try:
                jd = Path(app.folder) / "jd.md"
                # A symlinked jd.md is not the harness's file (the Go store refuses it too).
                theirs = "" if jd.is_symlink() else jd.read_text()
            except OSError:
                theirs = ""
            if jd_hash(theirs) == digest:
                reasons.append("same ad text")
        if reasons:
            out.append((app, ", ".join(reasons)))
    return out


# ------------------------------------------------------------------ Search rules
#
# The Owner's settings in workspace.json ``search_rules`` (SCHEMA.md), with per-Source
# caps in the ``sources`` registry. The Sweep drops new roles with them and
# ``meta.py create`` refuses a Lead that breaks one; the MCP server runs the same rules
# over saved Applications as check_rules and apply_rules.

# Days an "N months ago" label can mean: sites round anything from four weeks to just
# under the next month, so "1mo ago" is 28 to 61 days.
MONTH_MIN, MONTH_SPAN = 28, 33
DEFAULT_EXPIRY_WARNING_DAYS = 5

EXPIRED, BLOCKER, APPLICANT_CAP, LOCATION, CONTRACT_LENGTH = (
    "expired", "blocker", "applicant_cap", "location", "contract_length",
)
CLOSED, PULLED, DUPLICATE = "closed", "pulled", "duplicate"
REASONS = (EXPIRED, CLOSED, PULLED, DUPLICATE, BLOCKER, APPLICANT_CAP, LOCATION, CONTRACT_LENGTH)


class RulesError(ValueError):
    """workspace.json search_rules holds a value of the wrong shape."""


@dataclass
class Rules:
    max_posting_age_days: Optional[int] = None
    expiry_warning_days: int = DEFAULT_EXPIRY_WARNING_DAYS
    ambiguous_age_labels: dict = field(default_factory=dict)  # normalised label -> discard|keep
    max_applicants: dict = field(default_factory=dict)  # source name (lower) -> cap
    max_contract_months: Optional[int] = None
    source_age: dict = field(default_factory=dict)  # source name (lower) -> its own age limit

    def age_limit(self, source=""):
        return self.source_age.get(source_key(source), self.max_posting_age_days)

    def applicant_cap(self, source=""):
        return self.max_applicants.get(source_key(source))


def source_key(source):
    """The registry name a source string refers to: 'greenhouse:canva' -> 'greenhouse'."""
    return (source or "").split(":", 1)[0].strip().lower()


def normalise_label(label):
    return re.sub(r"\s+", " ", (label or "").strip().lower())


def _whole(value, what, minimum=0):
    if isinstance(value, bool) or not isinstance(value, int) or value < minimum:
        raise RulesError(f"search_rules.{what} wants a whole number of at least {minimum}")
    return value


def rules_from(raw, sources=()):
    """Rules from the search_rules object and the source registry's per-source rules."""
    rules = Rules()
    if raw is None:
        raw = {}
    if not isinstance(raw, dict):
        raise RulesError("search_rules wants an object")
    if raw.get("max_posting_age_days") is not None:
        rules.max_posting_age_days = _whole(raw["max_posting_age_days"], "max_posting_age_days", 1)
    if raw.get("expiry_warning_days") is not None:
        rules.expiry_warning_days = _whole(raw["expiry_warning_days"], "expiry_warning_days")
    if raw.get("max_contract_months") is not None:
        rules.max_contract_months = _whole(raw["max_contract_months"], "max_contract_months", 1)
    labels = raw.get("ambiguous_age_labels") or {}
    if not isinstance(labels, dict) or any(v not in ("discard", "keep") for v in labels.values()):
        raise RulesError('search_rules.ambiguous_age_labels maps a label to "discard" or "keep"')
    rules.ambiguous_age_labels = {normalise_label(k): v for k, v in labels.items()}
    caps = raw.get("max_applicants") or {}
    if not isinstance(caps, dict):
        raise RulesError("search_rules.max_applicants maps a source name to a cap")
    rules.max_applicants = {source_key(k): _whole(v, f"max_applicants.{k}") for k, v in caps.items()}
    for entry in sources:
        own = entry.get("rules") if isinstance(entry, dict) else None
        if not isinstance(own, dict):
            continue
        name = source_key(entry.get("name", ""))
        if own.get("max_applicants") is not None:
            rules.max_applicants[name] = _whole(own["max_applicants"], f"{name}.rules.max_applicants")
        if own.get("max_posting_age_days") is not None:
            rules.source_age[name] = _whole(own["max_posting_age_days"], f"{name}.rules.max_posting_age_days", 1)
    return rules


def load_rules(workspace):
    config = load(workspace)
    return rules_from(config.raw.get("search_rules"), config.source_registry)


# ------------------------------------------------------------------ posting age

@dataclass
class Age:
    """How old a posting is: exactly (min == max), at least min (max None), or a range."""
    min_days: int
    max_days: Optional[int]
    label: str = ""

    @property
    def exact(self):
        return self.max_days == self.min_days

    def text(self):
        if self.exact:
            return f"{self.min_days} days old"
        if self.max_days is None:
            return f"{self.min_days}+ days old"
        return f"{self.min_days}-{self.max_days} days old"


_UNITS = [
    (r"(?:h|hr|hrs|hour|hours|m|min|mins|minute|minutes)", 0, 0),
    (r"(?:d|day|days)", 1, 0),
    (r"(?:w|wk|wks|week|weeks)", 7, 6),
    (r"(?:mo|mos|mth|mths|month|months)", MONTH_MIN, MONTH_SPAN),
    (r"(?:y|yr|yrs|year|years)", 365, 364),
]


def parse_age_label(label):
    """An Age from a site's label ("14d ago", "Posted 30+ Days Ago", "1mo ago"), or None."""
    text = normalise_label(label)
    if not text:
        return None
    if re.search(r"\b(just posted|today|new|moments? ago|active today)\b", text):
        return Age(0, 0, label)
    if "yesterday" in text:
        return Age(1, 1, label)
    m = re.search(r"(\d+)\s*(\+)?\s*([a-z]+)", text)
    if not m:
        return None
    n, plus, unit = int(m.group(1)), bool(m.group(2)), m.group(3)
    for pattern, per, span in _UNITS:
        if re.fullmatch(pattern, unit):
            low = n * per
            high = None if plus else low + (span if per > 1 else 0)
            if per == MONTH_MIN and not plus:
                high = n * MONTH_MIN + MONTH_SPAN
            return Age(low, high, label)
    return None


def age_of(posted="", posted_label="", today=None):
    """The best Age known: the posted date wins over the label."""
    today = today or date.today()
    if posted:
        try:
            days = (today - datetime.strptime(posted, "%Y-%m-%d").date()).days
        except ValueError:
            days = None
        if days is not None:
            return Age(max(days, 0), max(days, 0), posted_label)
    return parse_age_label(posted_label)


@dataclass
class Finding:
    """One rule a role breaks. certain is False for a borderline age the Owner must judge."""
    reason: str
    note: str
    certain: bool = True
    advisory: bool = False  # flagged, never dismissed (a preference, not a rule)


def check_age(age, rules, source=""):
    """A Finding when the posting is past the age limit (age >= limit), else None.

    A label that may or may not be past it (a range across the limit) is borderline:
    ``ambiguous_age_labels`` decides it, else it is returned uncertain for the Owner."""
    limit = rules.age_limit(source)
    if limit is None or age is None:
        return None
    if age.min_days >= limit:
        return Finding(EXPIRED, f"{age.text()}{_label_tail(age)}; limit {limit} days")
    if age.max_days is not None and age.max_days < limit:
        return None
    decision = rules.ambiguous_age_labels.get(normalise_label(age.label))
    if decision == "keep":
        return None
    note = f"{age.text()}{_label_tail(age)}, borderline; limit {limit} days"
    return Finding(EXPIRED, note, certain=decision == "discard")


def _label_tail(age):
    return f' ("{age.label.strip()}")' if age.label.strip() else ""


CONTRACT_RE = re.compile(r"(\d{1,2})\s*(?:-|to)?\s*(?:\d{1,2}\s*)?[- ]?months?\b[^.\n]{0,20}?\b(contract|fixed[- ]term)", re.I)


def contract_months(text):
    m = CONTRACT_RE.search(text or "")
    return int(m.group(1)) if m else None


def evaluate(rules, *, source="", posted="", posted_label="", applicants=None, text="",
             blockers=None, today=None, closes="", listing=""):
    """Every Search rule a role breaks, in the order the report lists them."""
    findings = []
    today = today or date.today()
    if closes:
        try:
            past = datetime.strptime(closes, "%Y-%m-%d").date() < today
        except ValueError:
            past = False
        if past:
            findings.append(Finding(CLOSED, f"closed {closes}"))
    if listing in ("gone", "closed"):
        findings.append(Finding(PULLED, "the ad is gone" if listing == "gone"
                                else "the ad says it is closed"))
    age = check_age(age_of(posted, posted_label, today), rules, source)
    if age:
        findings.append(age)
    cap = rules.applicant_cap(source)
    if cap is not None and applicants is not None and applicants > cap:
        findings.append(Finding(APPLICANT_CAP, f"{applicants} applicants; {source_key(source)} cap {cap}"))
    if blockers and text:
        hits = blocker_hits(text, blockers)
        if hits:
            findings.append(Finding(BLOCKER, "; ".join(hits)))
    months = contract_months(text)
    if rules.max_contract_months and months and months > rules.max_contract_months:
        findings.append(Finding(CONTRACT_LENGTH, f"{months}-month contract; preferred at most "
                                f"{rules.max_contract_months}", advisory=True))
    return findings


def deciding(findings):
    """The Finding that dismisses the role (first certain, non-advisory), or None."""
    return next((f for f in findings if f.certain and not f.advisory), None)


# ---------------------------------------------------------------- ad blockers
# Visa, clearance and contract wording that decides an application before the writing
# starts. Moved here from the deleted signals.py; the app's own copy is
# internal/sweep/signals.go. The Sweep compiles a Workspace's blockers in Go now, so
# ``blocker_hits`` is called only with a caller-supplied list.

DEFAULT_BLOCKERS = [
    (r"australian citizens?(hip)?\b", "requires Australian citizenship"),
    (
        r"\b(nv1|nv2|nv-1|nv-2|agsva|negative vetting)\b|baseline clearance|security clearance",
        "requires an AU security clearance (citizens only)",
    ),
    # "PR" alone is also "PR review"/"pull request": only the capitalised
    # abbreviation next to residency wording counts.
    (
        r"permanent resident|permanent residency|(?-i:\bPR\b)\s+(holders?|status|only|required|or\s+citizen)"
        r"|(citizen(ship)?|resident)\s+or\s+(?-i:PR)\b|\b(?:AU|Australian)\s+(?-i:PR)\b",
        "asks for permanent residency",
    ),
    (
        r"(no|not|unable to|cannot|won't|will not)\s+(offer\s+|provide\s+)?(visa\s+)?sponsor",
        "states sponsorship is not available",
    ),
    (
        r"unrestricted work(ing)? rights|full working rights without restriction",
        "asks for unrestricted work rights (short-contract visas have a term limit)",
    ),
]

BLOCKERS = [(re.compile(pattern, re.I), label) for pattern, label in DEFAULT_BLOCKERS]

# A sentence that says the requirement does NOT apply ("citizenship is not
# required") must not count as a blocker.
NEGATION = re.compile(
    r"(?:\bnot|n't|\bno longer)\s+(?:be\s+)?(?:required|necessary|needed|essential|mandatory|a requirement)"
    r"|\b(?:no|without)\s+(?:\w+\s+){0,2}(?:requirement|need)\b"
    # A full stop ends the reach only before a space: ".NET" is a word, not a sentence end.
    r"|\bno\b(?:[^.;]|\.(?!\s)){0,40}\b(?:required|necessary|needed)\b"
    r"|\b(?:do|does|did)(?:n't|\s+not)\s+(?:need|require|have to)"
    r"|\bneed not\b|\bnot\s+need\s+to\b|\bnot\s+(?:a\s+)?(?:pre-?requisite|condition)",
    re.I,
)
# Equal-opportunity boilerplate lists citizens/residents as groups welcomed,
# not as a condition of the job.
EEO = re.compile(
    r"\b(?:equal opportunity|encourage[sd]?|welcomes?|welcomed|diversity|diverse|inclusive|inclusion|"
    r"all applicants|regardless|indigenous|aboriginal|torres strait|underrepresented)\b",
    re.I,
)


def _sentences(text):
    return [s for s in re.split(r"(?<=[.!?])\s+|\n+", text) if s.strip()]


def _search(pat, t):
    return pat.search(t) if isinstance(pat, re.Pattern) else re.search(pat, t, re.I)


def blocker_hits(text, blockers=None):
    """Labels of blockers present as real requirements: matched sentence by
    sentence, ignoring negated requirements and equal-opportunity boilerplate."""
    blockers = BLOCKERS if blockers is None else blockers
    sentences = _sentences(text)
    out = []
    for pattern, label in blockers:
        sponsor = "sponsor" in (
            pattern.pattern if isinstance(pattern, re.Pattern) else pattern
        )
        for sentence in sentences:
            if not _search(pattern, sentence):
                continue
            if not sponsor and (NEGATION.search(sentence) or EEO.search(sentence)):
                continue
            out.append(label)
            break
    return out
