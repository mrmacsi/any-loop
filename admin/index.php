<?php

require_once dirname(__DIR__).'/src/bootstrap.php';

use Tether\Services\Admin\FileStore;

$csrf = (string) getenv('TETHER_ADMIN_CSRF');
if ($csrf === '') {
    // Per-run secret: keeps Save working and signs the login cookie.
    $csrf = bin2hex(random_bytes(16));
}
$store = new FileStore(tether_dir());

// Username/password lives in runtime/admin-credentials.json (set with
// `php .tether/tether admin:set-password <user>`). Without it, only loopback works and no login is asked.
$credsFile = tether_admin_credentials_file();
$creds = is_file($credsFile) ? json_decode((string) file_get_contents($credsFile), true) : null;
$authOn = is_array($creds) && isset($creds['user'], $creds['hash']);
$sessionCookie = 'tether_admin';
$sessionValue = hash_hmac('sha256', 'session', $csrf);
$loggedIn = $authOn && hash_equals($sessionValue, (string) ($_COOKIE[$sessionCookie] ?? ''));

function respond(int $status, array $body): never
{
    http_response_code($status);
    header('Content-Type: application/json');
    echo json_encode($body);
    exit;
}

// Reject DNS-rebinding: only loopback Host headers, plus private LAN addresses
// when TETHER_ADMIN_LAN=1 (phone access). LAN access always needs the login.
$host = $_SERVER['HTTP_HOST'] ?? '';
$loopback = (bool) preg_match('/^(127\.0\.0\.1|localhost)(:\d+)?$/', $host);
$lanAllowed = getenv('TETHER_ADMIN_LAN') === '1';
$lan = $lanAllowed && (bool) preg_match('/^(10\.\d+\.\d+\.\d+|192\.168\.\d+\.\d+|172\.(1[6-9]|2\d|3[01])\.\d+\.\d+)(:\d+)?$/', $host);
if (! $loopback && ! $lan) {
    respond(403, ['error' => 'Bad host']);
}
if ($lan && ! $authOn) {
    respond(403, ['error' => 'LAN access needs a login: run php .tether/tether admin:set-password <user>']);
}

$api = $_GET['api'] ?? null;
if ($api === 'login' && $_SERVER['REQUEST_METHOD'] === 'POST') {
    $req = json_decode((string) file_get_contents('php://input'), true) ?: [];
    $okUser = $authOn && hash_equals((string) $creds['user'], (string) ($req['user'] ?? ''));
    $okPass = $authOn && password_verify((string) ($req['pass'] ?? ''), (string) $creds['hash']);
    if (! $okUser || ! $okPass) {
        respond(401, ['error' => 'Wrong username or password']);
    }
    setcookie($sessionCookie, $sessionValue, ['httponly' => true, 'samesite' => 'Strict', 'path' => '/']);
    respond(200, ['ok' => true]);
}
if ($api !== null && $authOn && ! $loggedIn) {
    respond(401, ['error' => 'Login required']);
}
if ($authOn && ! $loggedIn) {
?>
<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>any-loop admin login</title>
<script src="https://cdn.tailwindcss.com"></script>
</head>
<body class="grid min-h-screen place-items-center bg-slate-100 text-slate-800">
<form id="login" class="w-80 space-y-3 rounded bg-white p-6 shadow">
  <h1 class="text-lg font-semibold">any-loop admin</h1>
  <input name="user" autocomplete="username" placeholder="username" required class="w-full rounded border px-2 py-1">
  <input name="pass" type="password" autocomplete="current-password" placeholder="password" required class="w-full rounded border px-2 py-1">
  <button class="w-full rounded bg-slate-800 px-3 py-1 text-white">Sign in</button>
  <p id="err" class="text-sm text-red-600"></p>
</form>
<script>
document.getElementById('login').onsubmit = async (e) => {
  e.preventDefault();
  const f = e.target;
  const r = await fetch('?api=login', {method: 'POST', headers: {'Content-Type': 'application/json'}, body: JSON.stringify({user: f.user.value, pass: f.pass.value})});
  if (r.ok) location.reload(); else document.getElementById('err').textContent = (await r.json()).error;
};
</script>
</body>
</html>
<?php
    exit;
}

if ($api !== null) {
    try {
        if ($api === 'list') {
            respond(200, ['files' => $store->list()]);
        }
        if ($api === 'read') {
            respond(200, ['content' => $store->read((string) ($_GET['file'] ?? ''))]);
        }
        if ($api === 'save' && $_SERVER['REQUEST_METHOD'] === 'POST') {
            if (! hash_equals($csrf, $_SERVER['HTTP_X_CSRF_TOKEN'] ?? '')) {
                respond(403, ['error' => 'Bad CSRF token']);
            }
            $req = json_decode((string) file_get_contents('php://input'), true);
            $store->save((string) ($req['file'] ?? ''), (string) ($req['content'] ?? ''));
            respond(200, ['ok' => true]);
        }
        respond(404, ['error' => 'Unknown API']);
    } catch (RuntimeException $e) {
        respond(400, ['error' => $e->getMessage()]);
    }
}
?>
<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>any-loop admin</title>
<script src="https://cdn.tailwindcss.com"></script>
</head>
<body class="min-h-screen bg-slate-100 text-slate-800">
<header class="sticky top-0 z-10 flex flex-wrap items-center gap-3 border-b bg-white px-6 py-3">
  <h1 class="text-lg font-semibold">any-loop admin</h1>
  <select id="file" class="rounded border px-2 py-1 text-sm"></select>
  <span id="msg" class="ml-auto text-sm text-slate-500"></span>
</header>

<main class="mx-auto max-w-5xl space-y-6 p-6">
  <section id="channel" class="hidden space-y-6">
    <div id="stats" class="grid grid-cols-2 gap-3 md:grid-cols-4"></div>

    <div class="rounded-lg bg-white p-4 shadow">
      <div class="mb-3 flex flex-wrap items-center justify-between gap-2">
        <h2 class="font-semibold">Unread messages</h2>
        <div class="flex gap-2">
          <button id="delRead" class="rounded border border-amber-300 px-3 py-1 text-xs font-medium text-amber-800 hover:bg-amber-50">Delete read</button>
          <button id="clearAll" class="rounded bg-red-600 px-3 py-1 text-xs font-medium text-white hover:bg-red-700">Clear all messages</button>
        </div>
      </div>
      <ul id="unread" class="space-y-2"></ul>
    </div>

    <div class="rounded-lg bg-white p-4 shadow">
      <h2 class="mb-3 font-semibold">Open questions</h2>
      <div id="questions" class="space-y-4"></div>
    </div>

    <div class="rounded-lg bg-white p-4 shadow">
      <h2 class="mb-3 font-semibold">Tasks</h2>
      <ul id="tasks" class="divide-y"></ul>
    </div>

    <div class="rounded-lg bg-white p-4 shadow">
      <h2 class="mb-3 font-semibold">Agents</h2>
      <pre id="agents" class="overflow-x-auto rounded bg-slate-50 p-3 text-xs"></pre>
    </div>
  </section>

  <section class="rounded-lg bg-white p-4 shadow">
    <div class="mb-2 flex items-center justify-between">
      <h2 class="font-semibold">Raw file</h2>
      <div class="flex gap-2">
        <button id="format" class="rounded border px-3 py-1 text-sm hover:bg-slate-50">Format JSON</button>
        <button id="save" class="rounded bg-violet-600 px-3 py-1 text-sm text-white hover:bg-violet-700">Save</button>
      </div>
    </div>
    <textarea id="text" spellcheck="false" class="h-80 w-full rounded border p-2 font-mono text-xs"></textarea>
  </section>
</main>

<script>
const csrf = <?= json_encode($csrf) ?>;
const $ = id => document.getElementById(id);
const hdr = () => ({'X-CSRF-Token': csrf});
const say = (t, bad = false) => { $('msg').textContent = t; $('msg').className = 'ml-auto text-sm ' + (bad ? 'text-red-600' : 'text-slate-500'); };
let channel = null; // parsed tether.json, only while it is the open file

async function api(q, opts = {}) {
  const r = await fetch('?api=' + q, {...opts, headers: {...hdr(), ...(opts.headers || {})}});
  const j = await r.json();
  if (!r.ok) throw new Error(j.error);
  return j;
}
const el = (tag, cls = '', text = '') => { const n = document.createElement(tag); if (cls) n.className = cls; if (text) n.textContent = text; return n; };
const btn = (label, cls, fn) => { const b = el('button', 'rounded px-2 py-1 text-xs font-medium ' + cls, label); b.onclick = fn; return b; };
// Two-step confirm without window.confirm(): embedded browsers cancel native dialogs.
const arm = (b, fn) => {
  const label = b.textContent;
  let armed = false, timer = null;
  b.onclick = () => {
    if (!armed) {
      armed = true; b.textContent = 'Click again to confirm'; b.classList.add('ring-2', 'ring-red-400');
      timer = setTimeout(() => { armed = false; b.textContent = label; b.classList.remove('ring-2', 'ring-red-400'); }, 4000);
      return;
    }
    clearTimeout(timer); armed = false; fn();
  };
  return b;
};
const dangerBtn = (label, cls, fn) => arm(btn(label, cls, null), fn);
const pill = (text, cls) => el('span', 'rounded-full px-2 py-0.5 text-xs font-medium ' + cls, text);

async function saveChannel(data, message = 'Saved') {
  await api('save', {method: 'POST', body: JSON.stringify({file: 'tether.json', content: JSON.stringify(data, null, 2)})});
  say(message);
  await load();
}

function renderStats(d) {
  const unread = (d.user_communications || []).filter(m => !m.read).length;
  const open = (d.questions_for_user || []).length;
  const tasks = (d.tasks || []).length;
  const cards = [['Status', d.status || '-'], ['Unread', unread], ['Open questions', open], ['Tasks', tasks]];
  $('stats').replaceChildren(...cards.map(([k, v]) => {
    const c = el('div', 'rounded-lg bg-white p-4 shadow');
    c.append(el('div', 'text-xs uppercase tracking-wide text-slate-500', k), el('div', 'mt-1 text-xl font-semibold', String(v)));
    return c;
  }));
}

function renderUnread(d) {
  const list = (d.user_communications || []).filter(m => !m.read);
  const ul = $('unread');
  ul.replaceChildren();
  if (!list.length) ul.append(el('li', 'text-sm text-slate-500', 'No unread messages.'));
  list.forEach(m => {
    const li = el('li', 'flex items-start justify-between gap-3 rounded border p-3');
    const body = el('div', 'min-w-0');
    body.append(el('div', 'text-xs text-slate-500', `${m.author ?? ''} ${m.received_at ?? ''}`), el('div', 'break-words text-sm', m.text ?? ''));
    li.append(body, btn('Mark read', 'border hover:bg-slate-50', () => {
      m.read = true;
      saveChannel(channel, 'Marked read');
    }));
    ul.append(li);
  });
}

function renderQuestions(d) {
  const box = $('questions');
  box.replaceChildren();
  const qs = d.questions_for_user || [];
  if (!qs.length) box.append(el('p', 'text-sm text-slate-500', 'No open questions.'));
  qs.forEach((q, i) => {
    const card = el('div', 'rounded border p-3 space-y-2');
    const head = el('div', 'flex items-center gap-2 text-xs text-slate-500');
    head.append(pill(q.id ?? 'question', 'bg-amber-100 text-amber-800'));
    if (q.task_id) head.append(pill(q.task_id, 'bg-slate-100 text-slate-700'));
    const text = el('textarea', 'w-full rounded border p-2 text-sm'); text.rows = 2; text.value = q.question ?? '';
    const rec = el('input', 'w-full rounded border p-2 text-sm'); rec.value = q.recommendation ?? ''; rec.placeholder = 'Recommendation';
    const actions = el('div', 'flex gap-2');
    actions.append(
      btn('Save edit', 'bg-violet-600 text-white hover:bg-violet-700', () => {
        q.question = text.value; q.recommendation = rec.value;
        saveChannel(channel, 'Question updated');
      }),
      dangerBtn('Delete', 'bg-red-600 text-white hover:bg-red-700', () => {
        channel.questions_for_user.splice(i, 1);
        if (!channel.questions_for_user.length && channel.status === 'awaiting_user') channel.status = 'idle';
        saveChannel(channel, 'Question deleted');
      }),
    );
    card.append(head, text, rec, actions);
    box.append(card);
  });
}

function renderTasks(d) {
  const ul = $('tasks');
  ul.replaceChildren();
  const tasks = d.tasks || [];
  if (!tasks.length) ul.append(el('li', 'py-2 text-sm text-slate-500', 'No tasks.'));
  tasks.forEach((t, i) => {
    const li = el('li', 'flex items-center justify-between gap-3 py-2');
    const left = el('div', 'min-w-0');
    left.append(el('div', 'text-xs text-slate-500', `${t.id ?? ''} · ${t.status ?? ''}`), el('div', 'break-words text-sm', t.description ?? t.desc ?? ''));
    li.append(left);
    if ((t.status ?? '') === 'pending') {
      li.append(dangerBtn('Delete', 'border border-red-300 text-red-700 hover:bg-red-50', () => {
        channel.tasks.splice(i, 1);
        saveChannel(channel, 'Task deleted');
      }));
    }
    ul.append(li);
  });
}

async function load() {
  const file = $('file').value;
  try {
    say('');
    const text = (await api('read&file=' + encodeURIComponent(file))).content;
    $('text').value = text;
    if (file === 'tether.json') {
      channel = JSON.parse(text);
      $('channel').classList.remove('hidden');
      $('agents').textContent = JSON.stringify(channel.agents ?? {}, null, 2);
      renderStats(channel); renderUnread(channel); renderQuestions(channel); renderTasks(channel);
    } else {
      channel = null;
      $('channel').classList.add('hidden');
    }
  } catch (e) { say(e.message, true); }
}

async function init() {
  try {
    (await api('list')).files.forEach(f => $('file').add(new Option(f, f)));
    load();
  } catch (e) { say(e.message, true); }
}

arm($('delRead'), () => {
  if (!channel) return;
  const n = (channel.user_communications || []).filter(m => m.read).length;
  if (!n) return say('No read messages to delete.');
  channel.user_communications = (channel.user_communications || []).filter(m => !m.read);
  saveChannel(channel, `Deleted ${n} read message(s)`);
});
arm($('clearAll'), () => {
  if (!channel) return;
  const n = (channel.user_communications || []).length;
  if (!n) return say('No messages to clear.');
  channel.user_communications = [];
  saveChannel(channel, `Cleared ${n} message(s)`);
});
$('file').onchange = load;
$('format').onclick = () => {
  try { $('text').value = JSON.stringify(JSON.parse($('text').value), null, 2); say('Formatted'); }
  catch (e) { say('Not valid JSON: ' + e.message, true); }
};
$('save').onclick = async () => {
  try {
    await api('save', {method: 'POST', body: JSON.stringify({file: $('file').value, content: $('text').value})});
    say('Saved');
    load();
  } catch (e) { say(e.message, true); }
};
init();
</script>
</body>
</html>
