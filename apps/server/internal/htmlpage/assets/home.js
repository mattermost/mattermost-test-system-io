(function () {
  // Relative created_at label.
  function formatTime(dateString) {
    var date = new Date(dateString);
    if (isNaN(date.getTime())) return dateString;
    var diffMs = Date.now() - date.getTime();
    var diffMins = Math.floor(diffMs / 60000);
    if (diffMins < 1) return 'just now';
    if (diffMins < 60) return diffMins + 'm ago';
    var diffHours = Math.floor(diffMins / 60);
    if (diffHours < 24) return diffHours + 'h ago';
    var diffDays = Math.floor(diffHours / 24);
    if (diffDays < 7) return diffDays + 'd ago';
    return date.toLocaleDateString();
  }

  function applyRelativeTimes(root) {
    var scope = root || document;
    scope.querySelectorAll('time.run-time[datetime]').forEach(function (el) {
      var iso = el.getAttribute('datetime');
      if (iso) el.textContent = formatTime(iso);
    });
  }

  var repoSelect = document.getElementById('filter-repo');
  var branchSelect = document.getElementById('filter-branch');
  var eventSelect = document.getElementById('filter-event');
  var statusSelect = document.getElementById('filter-status');
  var causeSelect = document.getElementById('filter-cause');
  var clearLaneBtn = document.getElementById('clear-lane-filter');
  var clearAllBtn = document.getElementById('clear-all-filters');

  function navigateWithFilters(updates) {
    var params = new URLSearchParams(location.search);
    if (updates.clearAll) {
      params.delete('repository');
      params.delete('branch_filter');
      params.delete('event');
      params.delete('status');
      params.delete('cause');
      params.delete('lane');
      params.delete('window');
      params.delete('settled');
    } else {
      if (updates.repository !== undefined) {
        if (updates.repository) params.set('repository', updates.repository);
        else params.delete('repository');
        params.delete('branch_filter');
        params.delete('lane');
      }
      if (updates.branchFilter !== undefined) {
        if (updates.branchFilter) params.set('branch_filter', updates.branchFilter);
        else params.delete('branch_filter');
      }
      if (updates.event !== undefined) {
        if (updates.event) params.set('event', updates.event);
        else params.delete('event');
      }
      if (updates.status !== undefined) {
        if (updates.status) params.set('status', updates.status);
        else params.delete('status');
      }
      if (updates.cause !== undefined) {
        if (updates.cause) params.set('cause', updates.cause);
        else params.delete('cause');
      }
      if (updates.lane !== undefined) {
        if (updates.lane) params.set('lane', updates.lane);
        else params.delete('lane');
      }
    }
    params.delete('page');
    var q = params.toString();
    location.href = location.pathname + (q ? '?' + q : '');
  }

  function selectedRepository() {
    if (repoSelect) return repoSelect.value || '';
    return new URLSearchParams(location.search).get('repository') || '';
  }

  function selectedBranchFilter() {
    if (branchSelect) return branchSelect.value || '';
    return new URLSearchParams(location.search).get('branch_filter') || '';
  }

  function selectedEvent() {
    if (eventSelect) return eventSelect.value || '';
    return new URLSearchParams(location.search).get('event') || '';
  }

  function selectedStatus() {
    if (statusSelect) return statusSelect.value || '';
    return new URLSearchParams(location.search).get('status') || '';
  }

  function selectedCause() {
    if (causeSelect) return causeSelect.value || '';
    return new URLSearchParams(location.search).get('cause') || '';
  }

  function selectedLane() {
    return new URLSearchParams(location.search).get('lane') || '';
  }

  function liveFragmentURL() {
    var params = new URLSearchParams();
    var repo = selectedRepository();
    var branch = selectedBranchFilter();
    var event = selectedEvent();
    var status = selectedStatus();
    var cause = selectedCause();
    var lane = selectedLane();
    if (repo) params.set('repository', repo);
    if (branch) params.set('branch_filter', branch);
    if (event) params.set('event', event);
    if (status) params.set('status', status);
    if (cause) params.set('cause', cause);
    if (lane) params.set('lane', lane);
    var q = params.toString();
    return q ? '/reports/fragment/home-live?' + q : '/reports/fragment/home-live';
  }

  if (repoSelect) {
    repoSelect.addEventListener('change', function () {
      navigateWithFilters({ repository: repoSelect.value });
    });
  }
  if (branchSelect) {
    branchSelect.addEventListener('change', function () {
      navigateWithFilters({ branchFilter: branchSelect.value });
    });
  }
  if (eventSelect) {
    eventSelect.addEventListener('change', function () {
      navigateWithFilters({ event: eventSelect.value });
    });
  }
  if (statusSelect) {
    statusSelect.addEventListener('change', function () {
      navigateWithFilters({ status: statusSelect.value });
    });
  }
  if (causeSelect) {
    causeSelect.addEventListener('change', function () {
      navigateWithFilters({ cause: causeSelect.value });
    });
  }
  if (clearLaneBtn) {
    clearLaneBtn.addEventListener('click', function () {
      navigateWithFilters({ lane: '' });
    });
  }
  if (clearAllBtn) {
    clearAllBtn.addEventListener('click', function () {
      navigateWithFilters({ clearAll: true });
    });
  }

  var statusBtn = document.getElementById('connection-status');
  var statusDot = document.getElementById('connection-dot');
  var statusPing = document.getElementById('connection-ping');

  var ws = null;
  var reconnectTimer = null;
  // Set after the first open; later opens are reconnects.
  var lastLiveHTML = '';
  var refreshInFlight = false;
  var refreshQueued = false;
  var forceQueued = false;

  function liveInner() {
    return document.getElementById('run-card-live-inner');
  }

  function liveCard() {
    return document.getElementById('run-card-live');
  }

  function reloadForStructuralChange() {
    location.reload();
  }

  function isTerminalEvent(msg) {
    if (!msg || !msg.type) return false;
    if (msg.type === 'home.live.changed') {
      return !!(msg.payload && msg.payload.terminal);
    }
    if (msg.type === 'report_updated') return true;
    return false;
  }

  function shouldRefreshFromEvent(type) {
    if (!type) return false;
    if (type === 'home.live.changed') return true;
    if (type === 'report_created' || type === 'report_updated') return true;
    return false;
  }

  function refreshLiveRows(opts) {
    opts = opts || {};
    if (refreshInFlight) {
      refreshQueued = true;
      forceQueued = forceQueued || !!opts.forceStaticRefresh;
      return;
    }
    refreshInFlight = true;
    fetch(liveFragmentURL(), { credentials: 'same-origin' })
      .then(function (res) {
        if (!res.ok) throw new Error('live fragment failed');
        return res.json();
      })
      .then(function (data) {
        var html = data.html || '';
        var count = typeof data.count === 'number' ? data.count : 0;
        var inner = liveInner();
        var card = liveCard();

        if (!card && count > 0) {
          reloadForStructuralChange();
          return;
        }
        if (card && count === 0) {
          reloadForStructuralChange();
          return;
        }
        if (opts.forceStaticRefresh) {
          reloadForStructuralChange();
          return;
        }

        if (!inner) {
          lastLiveHTML = '';
          return;
        }

        if (html === lastLiveHTML) {
          return;
        }

        inner.innerHTML = html;
        lastLiveHTML = html;
        var countEl = document.getElementById('run-card-live-count');
        if (countEl) countEl.textContent = String(count);
        applyRelativeTimes(inner);
      })
      .catch(function () {})
      .finally(function () {
        refreshInFlight = false;
        if (refreshQueued) {
          // Rerun with any force flag from calls made while in flight.
          var next = { forceStaticRefresh: forceQueued };
          refreshQueued = false;
          forceQueued = false;
          refreshLiveRows(next);
        }
      });
  }

  function seedLiveSnapshot() {
    var inner = liveInner();
    if (inner) {
      lastLiveHTML = inner.innerHTML;
    }
  }

  function setStatus(state) {
    if (!statusBtn || !statusDot) return;
    statusBtn.classList.remove('connected', 'disconnected');
    if (state === 'connected') {
      statusBtn.classList.add('connected');
      statusBtn.title = 'Live updates active';
      statusBtn.setAttribute('aria-label', 'Live updates active');
      if (statusPing) statusPing.classList.remove('hidden');
    } else if (state === 'disconnected') {
      statusBtn.classList.add('disconnected');
      statusBtn.title = 'Disconnected - click to reconnect';
      statusBtn.setAttribute('aria-label', 'Disconnected - click to reconnect');
      if (statusPing) statusPing.classList.add('hidden');
    } else {
      statusBtn.title = 'Connecting to server...';
      statusBtn.setAttribute('aria-label', 'Connecting to server...');
      if (statusPing) statusPing.classList.add('hidden');
    }
  }

  function connect() {
    if (!statusBtn || !statusDot) return;
    if (reconnectTimer) {
      clearTimeout(reconnectTimer);
      reconnectTimer = null;
    }
    if (ws) {
      // Detach handlers so the old socket can't reconnect or refresh.
      ws.onopen = ws.onmessage = ws.onclose = ws.onerror = null;
      try {
        ws.close();
      } catch (_) {}
      ws = null;
    }
    setStatus('connecting');
    var proto = location.protocol === 'https:' ? 'wss:' : 'ws:';
    ws = new WebSocket(proto + '//' + location.host + '/api/v1/ws');
    ws.onopen = function () {
      setStatus('connected');
      // Check on every successful connection, including the first: a run may
      // have started before it, while the page had no live card.
      refreshLiveRows();
    };
    ws.onmessage = function (ev) {
      try {
        var msg = JSON.parse(ev.data);
        if (!shouldRefreshFromEvent(msg.type)) return;
        refreshLiveRows({ forceStaticRefresh: isTerminalEvent(msg) });
      } catch (_) {}
    };
    ws.onclose = function () {
      setStatus('disconnected');
      ws = null;
      if (!reconnectTimer) {
        reconnectTimer = setTimeout(function () {
          reconnectTimer = null;
          connect();
        }, 5000);
      }
    };
    ws.onerror = function () {
      setStatus('disconnected');
    };
  }

  if (statusBtn) {
    statusBtn.addEventListener('click', function () {
      if (statusBtn.classList.contains('disconnected')) {
        connect();
      }
    });
    connect();
  }

  seedLiveSnapshot();
  // Returning to the tab: check for live runs even when none were shown.
  document.addEventListener('visibilitychange', function () {
    if (document.hidden) return;
    refreshLiveRows();
    if (liveCard()) applyRelativeTimes();
  });

  applyRelativeTimes();
})();
