(function () {
  "use strict";

  var key = "rolecall-search-return";
  var queue = document.getElementById("rows");
  var record = document.getElementById("record");
  var split = document.querySelector(".split");
  var search = document.querySelector(".masthead-search");
  var back = document.querySelector(".queue-back");
  var disclosures = ["expired", "closed", "more-today"];
  var page = location.pathname.split("/").pop();
  var origin;
  try {
    origin = JSON.parse(sessionStorage.getItem(key));
  } catch {
    return;
  }

  function ordinaryClick(event) {
    return !event.defaultPrevented && event.button === 0 &&
      !event.altKey && !event.ctrlKey && !event.metaKey && !event.shiftKey;
  }

  function remember(value) {
    try {
      sessionStorage.setItem(key, JSON.stringify(value));
    } catch {
      // The links still work when the browser disallows storage.
    }
  }

  if (back && origin && document.referrer) {
    var referrer = new URL(document.referrer);
    if (referrer.origin === location.origin && referrer.pathname === back.pathname &&
        origin.page === back.pathname.split("/").pop() && referrer.search === origin.query) {
      back.search = origin.query;
      back.addEventListener("click", function (event) {
        if (ordinaryClick(event)) {
          origin.returning = true;
          remember(origin);
        }
      });
    }
  } else if (!back && origin && origin.returning && origin.page === page && origin.query === location.search) {
    origin.returning = false;
    remember(origin);
    for (var id of origin.open) {
      var disclosure = document.getElementById(id);
      if (disclosure) {
        disclosure.open = true;
      }
    }
    split.dataset.pane = origin.pane;
    requestAnimationFrame(function () {
      queue.scrollTo(origin.queueLeft, origin.queueTop);
      record.scrollTop = origin.recordTop;
    });
  }

  if (!back && search) {
    search.addEventListener("click", function (event) {
      if (!ordinaryClick(event)) {
        return;
      }
      remember({
        page: page,
        query: location.search,
        pane: split.dataset.pane,
        queueTop: queue.scrollTop,
        queueLeft: queue.scrollLeft,
        recordTop: record.scrollTop,
        open: disclosures.filter(function (id) {
          var disclosure = document.getElementById(id);
          return disclosure && disclosure.open;
        })
      });
    });
  }
})();
