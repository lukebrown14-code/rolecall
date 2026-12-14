"""urlcheck: the addresses in a document, and what each check may say about them.

Every case injects a fetcher, so nothing here uses the network. The build's own use of
it (a dead link fails, a blocked site only warns) is in test_build.py.
"""

import sys
from pathlib import Path


SCRIPTS = Path(__file__).resolve().parents[1] / "scripts"
sys.path.insert(0, str(SCRIPTS))
import httpfetch  # noqa: E402
import urlcheck  # noqa: E402


def fake(table):
    """A fetcher: None answers, a status raises that HTTP error, 0 is a connection failure."""

    def fetcher(url, timeout=0, max_bytes=0):
        outcome = table[url]
        if outcome is not None:
            raise httpfetch.FetchError(f"{url} -- failed", status=outcome or None)

    return fetcher


def test_urls_in_trims_markdown_punctuation():
    text = "See [site](https://a.test/p) and https://b.test/x_(y). Also https://c.test/z, ok."
    assert urlcheck.urls_in(text) == [
        "https://a.test/p",
        "https://b.test/x_(y)",
        "https://c.test/z",
    ]


def test_dead_blocked_and_unreachable_are_told_apart():
    table = {
        "https://ok.test": None,
        "https://gone.test": 404,
        "https://old.test": 410,
        "https://bot.test": 999,
        "https://down.test": 0,
    }
    results = urlcheck.check(list(table), fetcher=fake(table))
    assert results["https://ok.test"][0] == "ok"
    assert results["https://gone.test"][0] == "dead"
    assert results["https://old.test"][0] == "dead"
    assert results["https://bot.test"][0] == "unverified"
    assert results["https://down.test"][0] == "unreachable"
    assert sorted(urlcheck.failures(results)) == [
        "https://down.test",
        "https://gone.test",
        "https://old.test",
    ]
    assert urlcheck.unverified(results) == ["https://bot.test"]


def test_everything_unreachable_is_offline_not_failure():
    table = {"https://a.test": 0, "https://b.test": 0}
    results = urlcheck.check(list(table), fetcher=fake(table))
    assert urlcheck.offline(results) and urlcheck.failures(results) == []
