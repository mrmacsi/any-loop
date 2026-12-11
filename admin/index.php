<?php

require_once dirname(__DIR__).'/src/bootstrap.php';

use Tether\Services\Admin\FileStore;

$csrf = (string) getenv('TETHER_ADMIN_CSRF');
$adminToken = (string) getenv('TETHER_ADMIN_TOKEN');
$store = new FileStore(tether_dir());

function respond(int $status, array $body): never
{
    http_response_code($status);
    header('Content-Type: application/json');
    echo json_encode($body);
    exit;
}

// Reject DNS-rebinding: only loopback Host headers.
if (! preg_match('/^(127\.0\.0\.1|localhost)(:\d+)?$/', $_SERVER['HTTP_HOST'] ?? '')) {
    respond(403, ['error' => 'Bad host']);
}

$api = $_GET['api'] ?? null;
if ($api !== null) {
    if ($adminToken !== '' && ! hash_equals($adminToken, $_SERVER['HTTP_X_ADMIN_TOKEN'] ?? '')) {
        respond(401, ['error' => 'Admin token required']);
    }
    try {
        if ($api === 'list') {
            respond(200, ['files' => $store->list()]);
        }
        if ($api === 'read') {
            respond(200, ['content' => $store->read((string) ($_GET['file'] ?? ''))]);
        }
        if ($api === 'save' && $_SERVER['REQUEST_METHOD'] === 'POST') {
            if ($csrf === '' || ! hash_equals($csrf, $_SERVER['HTTP_X_CSRF_TOKEN'] ?? '')) {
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
<meta charset="utf-8">
<title>any-loop admin</title>
<style>body{font:14px sans-serif;margin:1em}textarea{width:100%;height:70vh;font:13px monospace}</style>
<h1>any-loop admin</h1>
<p>
  <select id="file"></select>
  <?php if ($adminToken !== ''): ?><input id="tok" placeholder="admin token (TETHER_ADMIN_TOKEN)" type="password"><?php endif; ?>
  <button id="save">Save</button> <span id="msg"></span>
</p>
<textarea id="text" spellcheck="false"></textarea>
<script>
const csrf = <?= json_encode($csrf) ?>;
const $ = id => document.getElementById(id);
const hdr = () => ({'X-Admin-Token': ($('tok')?.value ?? ''), 'X-CSRF-Token': csrf});
const say = t => $('msg').textContent = t;
async function api(q, opts = {}) {
  const r = await fetch('?api=' + q, {...opts, headers: hdr()});
  const j = await r.json();
  if (!r.ok) throw new Error(j.error);
  return j;
}
async function load() {
  try { say(''); $('text').value = (await api('read&file=' + encodeURIComponent($('file').value))).content; }
  catch (e) { say(e.message); }
}
async function init() {
  try {
    (await api('list')).files.forEach(f => $('file').add(new Option(f, f)));
    load();
  } catch (e) { say(e.message); }
}
$('file').onchange = load;
if ($('tok')) $('tok').onchange = () => { $('file').length = 0; init(); };
$('save').onclick = async () => {
  try {
    await api('save', {method: 'POST', body: JSON.stringify({file: $('file').value, content: $('text').value})});
    say('Saved');
  } catch (e) { say(e.message); }
};
init();
</script>
