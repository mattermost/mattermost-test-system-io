(function () {
  var MAIN_ID = 'tsio-page-main';
  var activeController = null;
  var pendingUrl = null;

  function getMain() {
    return document.getElementById(MAIN_ID);
  }

  function stripHash(rawUrl) {
    var u = new URL(rawUrl, location.href);
    u.hash = '';
    return u.pathname + u.search;
  }

  function buildSelectUrl(sel) {
    var base = new URL(pendingUrl || location.href, location.href);
    var params = base.searchParams;
    var name = sel.getAttribute('name');
    if (!name) return null;
    var val = (sel.value || '').trim();
    if (!val) {
      params.delete(name);
    } else {
      params.set(name, val);
    }
    params.delete('page');
    params.delete('cursor');
    var q = params.toString();
    return base.pathname + (q ? '?' + q : '');
  }

  function captureAnchor(triggerEl) {
    var scrollX = window.scrollX;
    var scrollY = window.scrollY;
    var anchor = triggerEl && triggerEl.closest ? triggerEl.closest('[data-kpi-anchor]') : null;
    if (!anchor) {
      return { key: null, topBefore: 0, scrollX: scrollX, scrollY: scrollY };
    }
    return {
      key: anchor.getAttribute('data-kpi-anchor'),
      topBefore: anchor.getBoundingClientRect().top,
      scrollX: scrollX,
      scrollY: scrollY,
    };
  }

  function restoreScroll(snap) {
    if (snap && snap.key) {
      var nextAnchor = document.querySelector('[data-kpi-anchor="' + snap.key + '"]');
      if (nextAnchor) {
        var topAfter = nextAnchor.getBoundingClientRect().top;
        var deltaY = topAfter - snap.topBefore;
        window.scrollTo(snap.scrollX, Math.max(0, window.scrollY + deltaY));
        return;
      }
    }
    window.scrollTo(snap ? snap.scrollX : 0, snap ? snap.scrollY : 0);
  }

  function navigateInPlace(targetUrl, snap, pushHistory) {
    var main = getMain();
    if (!main || !window.fetch || !window.DOMParser) {
      location.href = targetUrl;
      return;
    }
    if (activeController) {
      activeController.abort();
    }
    var controller = new AbortController();
    activeController = controller;
    pendingUrl = targetUrl;
    main.classList.add('kpi-loading');

    fetch(targetUrl, {
      credentials: 'same-origin',
      headers: { 'X-Requested-With': 'tsio-kpi-pjax' },
      signal: controller.signal,
    })
      .then(function (resp) {
        if (!resp.ok) throw new Error('HTTP ' + resp.status);
        return resp.text();
      })
      .then(function (htmlText) {
        if (activeController !== controller) return;
        activeController = null;
        pendingUrl = null;
        var doc = new DOMParser().parseFromString(htmlText, 'text/html');
        var nextMain = doc.getElementById(MAIN_ID);
        if (!nextMain) {
          location.href = targetUrl;
          return;
        }
        main.innerHTML = nextMain.innerHTML;
        if (doc.title) document.title = doc.title;
        if (pushHistory) {
          history.pushState({ kpi: true }, '', targetUrl);
        }
        main.classList.remove('kpi-loading');
        restoreScroll(snap);
      })
      .catch(function (err) {
        if (err && err.name === 'AbortError') return;
        if (activeController !== controller) return;
        activeController = null;
        pendingUrl = null;
        main.classList.remove('kpi-loading');
        location.href = targetUrl;
      });
  }

  document.addEventListener('click', function (e) {
    if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) {
      return;
    }
    var link = e.target && e.target.closest
      ? e.target.closest('#' + MAIN_ID + ' a.kpi-subnav-link, #' + MAIN_ID + ' a.kpi-pill, #' + MAIN_ID + ' a.kpi-btn-ghost, #' + MAIN_ID + ' a.btn-page')
      : null;
    if (!link) return;
    if (link.target && link.target !== '_self') return;

    var rawHref = link.getAttribute('href');
    if (!rawHref) return;
    var parsed;
    try {
      parsed = new URL(rawHref, location.href);
    } catch (_) {
      return;
    }
    if (parsed.origin !== location.origin || parsed.pathname.indexOf('/kpi') !== 0) {
      return;
    }
    e.preventDefault();
    var targetUrl = stripHash(parsed.href);
    navigateInPlace(targetUrl, captureAnchor(link), true);
  });

  document.addEventListener('change', function (e) {
    var sel = e.target && e.target.closest ? e.target.closest('select[data-kpi-filter]') : null;
    if (!sel) return;
    var targetUrl = buildSelectUrl(sel);
    if (!targetUrl) return;
    navigateInPlace(targetUrl, captureAnchor(sel), true);
  });

  document.addEventListener('click', function (e) {
    var btn = e.target && e.target.closest ? e.target.closest('button[data-kpi-dismiss]') : null;
    if (!btn) return;
    var box = btn.closest('.kpi-banner');
    if (box) box.remove();
  });

  document.addEventListener('click', function (e) {
    var t = e.target && e.target.closest ? e.target : null;
    if (!t) return;
    var opener = t.closest('button[data-kpi-dialog-open]');
    if (opener) {
      var dlg = document.getElementById(opener.getAttribute('data-kpi-dialog-open'));
      if (dlg && dlg.showModal && !dlg.open) dlg.showModal();
      return;
    }
    var copy = t.closest('button[data-kpi-copy]');
    if (!copy) return;
    var status = copy.closest('dialog').querySelector('[data-kpi-copy-status]');
    var text = copy.getAttribute('data-kpi-copy').split(' ').map(function (id) {
      return document.getElementById(id).value;
    }).join('\n\n');
    function say(msg) { if (status) status.textContent = msg; }
    if (!navigator.clipboard || !navigator.clipboard.writeText) {
      say('Clipboard unavailable — copy from the fields above.');
      return;
    }
    navigator.clipboard.writeText(text).then(
      function () { say('Copied Jira summary and description.'); },
      function () { say('Clipboard permission denied — copy from the fields above.'); }
    );
  });

  document.addEventListener('close', function (e) {
    var status = e.target && e.target.querySelector ? e.target.querySelector('[data-kpi-copy-status]') : null;
    if (status) status.textContent = '';
  }, true);

  window.addEventListener('popstate', function () {
    pendingUrl = null;
    if (location.pathname.indexOf('/kpi') !== 0) return;
    navigateInPlace(location.pathname + location.search, { key: null, topBefore: 0, scrollX: window.scrollX, scrollY: window.scrollY }, false);
  });
})();
