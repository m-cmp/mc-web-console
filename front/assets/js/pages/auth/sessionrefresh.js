// Session refresh page (WEB-BUG-026).
// The front server sends this page with 401 on the same URL when the page token is rejected.
// It refreshes the token once, checks the new token once, then reloads the page or goes to login.
// The server still decides on every request whether the page opens; the attempt count only stops
// the browser from looping.

const ATTEMPTS_KEY = 'mcwcSessionRefreshAttempts';
const ATTEMPT_WINDOW_MS = 5 * 60 * 1000;
const MAX_ATTEMPTS = 2;
const OVERALL_TIMEOUT_MS = 15 * 1000;
const COOKIE_WAIT_MS = 2 * 1000;
const VERIFY_TIMEOUT_MS = 5 * 1000;

let finished = false;

function goLogin() {
  if (finished) return;
  finished = true;
  window.location.replace('/auth/login');
}

function reloadPage() {
  if (finished) return;
  finished = true;
  window.location.reload();
}

function readCookie(name) {
  for (const cookie of document.cookie.split(';')) {
    const [key, value] = cookie.trim().split('=');
    if (key === name) return value;
  }
  return null;
}

// Records this attempt for the tab. Returns false when the tab already used its attempts
// or sessionStorage cannot be written.
function recordAttempt() {
  try {
    const now = Date.now();
    let list = [];
    try {
      list = JSON.parse(sessionStorage.getItem(ATTEMPTS_KEY) || '[]');
    } catch (e) {
      list = [];
    }
    if (!Array.isArray(list)) list = [];
    list = list.filter((t) => typeof t === 'number' && now - t >= 0 && now - t < ATTEMPT_WINDOW_MS);
    if (list.length >= MAX_ATTEMPTS) return false;
    list.push(now);
    const saved = JSON.stringify(list);
    sessionStorage.setItem(ATTEMPTS_KEY, saved);
    return sessionStorage.getItem(ATTEMPTS_KEY) === saved;
  } catch (e) {
    return false;
  }
}

function sleep(ms) {
  return new Promise((resolve) => { setTimeout(resolve, ms); });
}

async function waitCookieChange(name, before, timeoutMs) {
  const until = Date.now() + timeoutMs;
  while (Date.now() < until) {
    const now = readCookie(name);
    if (now && now !== before) return true;
    await sleep(100);
  }
  return false;
}

async function verifyToken() {
  const controller = new AbortController();
  const timer = setTimeout(() => controller.abort(), VERIFY_TIMEOUT_MS);
  try {
    const response = await fetch('/api/verifytoken', {
      method: 'POST',
      redirect: 'manual',
      credentials: 'same-origin',
      cache: 'no-store',
      signal: controller.signal,
    });
    return response.status;
  } catch (e) {
    return 0;
  } finally {
    clearTimeout(timer);
  }
}

async function refreshSession() {
  const before = readCookie('Authorization');
  if (!recordAttempt()) {
    goLogin();
    return;
  }

  let ok = false;
  try {
    ok = await webconsolejs['common/cookie/authcookie'].refreshCookieAccessToken({ force: true });
  } catch (e) {
    ok = false;
  }

  if (!ok) {
    // Another tab may have refreshed the token at the same time.
    const changed = await waitCookieChange('Authorization', before, COOKIE_WAIT_MS);
    if (!changed) {
      goLogin();
      return;
    }
    try {
      webconsolejs['common/storage/sessionstorage'].setSessionCurrentUserToken();
      webconsolejs['common/storage/sessionstorage'].setSessionCurrentUserRefreshToken();
    } catch (e) {
      // sessionStorage sync failure does not change the server decision
    }
  }

  const status = await verifyToken();
  if (status === 401) {
    goLogin();
    return;
  }
  reloadPage();
}

setTimeout(goLogin, OVERALL_TIMEOUT_MS);
refreshSession().catch(goLogin);
