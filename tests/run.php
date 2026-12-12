<?php

/**
 * Tether micro test-runner (zero dependency, matching the folder's constraint:
 * NO Composer/console framework - do not "improve" this into PHPUnit unless the
 * folder ever gains a composer.json of its own).
 *
 *   php .tether/tests/run.php        # run all tests, exit 0 pass / 1 fail
 *
 * Uses an ISOLATED channel file via TETHER_CHANNEL_FILE so it can never touch
 * the live tether.json.
 */

// Isolate BEFORE bootstrap so every helper resolves the temp channel.
$tmpChannel = sys_get_temp_dir().'/tether-test-'.getmypid().'.json';
putenv('TETHER_CHANNEL_FILE='.$tmpChannel);
$_ENV['TETHER_CHANNEL_FILE'] = $tmpChannel;
// Never let a test send a real Telegram message (see tether_telegram_call).
putenv('TETHER_NO_TELEGRAM=1');
$_ENV['TETHER_NO_TELEGRAM'] = '1';

require_once dirname(__DIR__).'/src/bootstrap.php';

use Tether\Console\ExitCode;
use Tether\Console\Input;
use Tether\Services\Channel\ChannelStore;
use Tether\Services\System\Daemons;
use Tether\Support\DeepMerge;

$failures = [];
$passed = 0;

function check(string $name, bool $condition): void
{
    global $failures, $passed;
    if ($condition) {
        $passed++;
        fwrite(STDOUT, "  ok  {$name}\n");
    } else {
        $failures[] = $name;
        fwrite(STDOUT, "FAIL  {$name}\n");
    }
}

// ── Input ──────────────────────────────────────────────────────────────────
$input = new Input(['add', 'Task A', '--status=analysing', '--force', '--result=done, all']);
check('Input: positionals', $input->positionals() === ['add', 'Task A']);
check('Input: flag with value', $input->flag('status') === 'analysing');
check('Input: bare flag', $input->hasFlag('force') && $input->flag('force') === '');
check('Input: value keeps commas/spaces', $input->flag('result') === 'done, all');
check('Input: missing flag default', $input->flag('nope', 'dflt') === 'dflt');

$ids = new Input(['a,b', 'c', 'b']);
check('Input: idList splits commas + dedupes', $ids->idList() === ['a', 'b', 'c']);

$roundTrip = new Input(['x', '--k=v', '--b']);
check('Input: toArgv round-trip', $roundTrip->toArgv() === ['x', '--k=v', '--b']);

// ── DeepMerge ─────────────────────────────────────────────────────────────
$merged = DeepMerge::merge(
    ['agents' => ['coder' => ['last_seen' => 'old'], 'supervisor' => ['last_seen' => 'sup']], 'n' => 1],
    ['agents' => ['coder' => ['last_seen' => 'new']]],
);
check('DeepMerge: nested key updated', $merged['agents']['coder']['last_seen'] === 'new');
check('DeepMerge: sibling preserved', $merged['agents']['supervisor']['last_seen'] === 'sup');
check('DeepMerge: unrelated key preserved', $merged['n'] === 1);
check('DeepMerge: lists replace not merge', DeepMerge::merge(['a' => [1, 2]], ['a' => [3]])['a'] === [3]);

// ── ExitCode layering ─────────────────────────────────────────────────────
check('ExitCode: only generic codes in Console', ExitCode::OK === 0 && ExitCode::ERROR === 1 && ExitCode::NOTHING === 2
    && ! defined(ExitCode::class.'::BLOCKED_TASK') && ! defined(ExitCode::class.'::STOOD_DOWN'));
check('TaskExitCode: wire-compatible', \Tether\Commands\Task\TaskExitCode::BLOCKED_ACTIVE_TASK === 3
    && \Tether\Commands\Task\TaskExitCode::BLOCKED_OPEN_COMMUNICATION === 4);
check('SupervisorExitCode: wire-compatible', \Tether\Commands\Supervisor\SupervisorExitCode::STOOD_DOWN === 5);

// ── ChannelStore against the isolated channel ─────────────────────────────
file_put_contents($tmpChannel, json_encode([
    'status' => 'idle',
    'user_communications' => [
        ['id' => 'm1', 'text' => 'hello', 'received_at' => gmdate('c'), 'read' => false, 'author' => 'human'],
        ['id' => 'm2', 'text' => 'seen', 'received_at' => gmdate('c'), 'read' => true, 'author' => 'human'],
    ],
    'tasks' => [],
    'agents' => ['coder' => [], 'supervisor' => []],
]));

$store = new ChannelStore;
check('ChannelStore: read parses channel', ($store->read()['status'] ?? null) === 'idle');
check('ChannelStore: unread filter', count($store->unreadMessages()) === 1 && $store->unreadMessages()[0]['id'] === 'm1');
check('ChannelStore: markRead by id', $store->markRead(['m1']) && $store->unreadMessages() === []);

$mutated = $store->mutate(function (array $data): array {
    $data['status'] = 'working';

    return $data;
});
check('ChannelStore: locked mutate persists', $mutated && ($store->read()['status'] ?? null) === 'working');

// ── Kernel dispatch (via subprocess, isolated channel) ────────────────────
$bin = escapeshellarg(PHP_BINARY);
$tether = escapeshellarg(dirname(__DIR__).'/tether');
$env = 'TETHER_CHANNEL_FILE='.escapeshellarg($tmpChannel).' TETHER_NO_TELEGRAM=1 ';

exec($env.$bin.' '.$tether.' inbox:read --json 2>/dev/null', $outLines, $code);
check('Kernel: inbox:read exit 2 when no unread', $code === ExitCode::NOTHING);
$payload = json_decode(implode("\n", $outLines), true);
check('Kernel: inbox:read json shape', is_array($payload) && $payload['has_unread'] === false && $payload['unread_count'] === 0);

exec($env.$bin.' '.$tether.' nope:cmd 2>&1', $badLines, $badCode);
check('Kernel: unknown command exit 1', $badCode === ExitCode::ERROR);

exec($env.$bin.' '.$tether.' --help 2>/dev/null', $helpLines, $helpCode);
check('Kernel: top-level --help lists commands', $helpCode === ExitCode::OK
    && str_contains(implode("\n", $helpLines), 'inbox:read'));

$proposal = escapeshellarg('{"status":"awaiting_user","next_actions":["x"]}');
exec("printf '%s' {$proposal} | {$env}{$bin} {$tether} state:write", $writeLines, $writeCode);
check('Kernel: state:write applies fields', $writeCode === ExitCode::OK
    && ($store->read()['status'] ?? null) === 'awaiting_user'
    && ($store->read()['next_actions'] ?? null) === ['x']);
check('Kernel: state:write preserves user_communications', count($store->messages()) === 2);

// ── human:message (terminal -> channel, same shape as a Telegram message) ──
exec($env.$bin.' '.$tether.' human:message '.escapeshellarg('hello from the terminal').' 2>&1', $humanLines, $humanCode);
$injected = $store->unreadMessages();
check('human:message: exit 0 + queued line', $humanCode === ExitCode::OK
    && str_contains(implode("\n", $humanLines), 'Message queued as cli-'));
check('human:message: telegram-identical shape', count($injected) === 1
    && str_starts_with($injected[0]['id'], 'cli-')
    && $injected[0]['text'] === 'hello from the terminal'
    && $injected[0]['read'] === false
    && ($injected[0]['author'] ?? null) === 'human'
    && isset($injected[0]['received_at']));
exec($env.$bin.' '.$tether.' inbox:read --peek 2>/dev/null', $peekLines, $peekCode);
check('inbox:read --peek: shows unread, leaves it unread', $peekCode === ExitCode::OK
    && str_contains(implode("\n", $peekLines), 'hello from the terminal')
    && count($store->unreadMessages()) === 1);
exec($env.$bin.' '.$tether.' inbox:read --json 2>/dev/null', $pickupLines, $pickupCode);
$pickup = json_decode(implode("\n", $pickupLines), true);
check('human:message: picked up by inbox:read', $pickupCode === ExitCode::OK
    && ($pickup['unread_count'] ?? 0) === 1
    && ($pickup['messages'][0]['text'] ?? null) === 'hello from the terminal');
exec($env.$bin.' '.$tether.' human:message 2>&1', $emptyLines, $emptyCode);
check('human:message: empty text rejected', $emptyCode === ExitCode::ERROR);

// ── Task gates (the riskiest legacy logic) via kernel on isolated channel ──
// --no-notify everywhere so tests never ping the real Telegram chat.
file_put_contents($tmpChannel, json_encode([
    'status' => 'working',
    'user_communications' => [],
    'questions_for_user' => [],
    'tasks' => [],
    'agents' => ['coder' => [], 'supervisor' => []],
]));

exec($env.$bin.' '.$tether.' task:add "Gate test A" "Gate test B" --no-notify 2>&1', $addLines, $addCode);
$taskIds = [];
foreach ($addLines as $line) {
    if (preg_match('/(t-[a-f0-9]{8})/', $line, $m)) {
        $taskIds[] = $m[1];
    }
}
check('Task: add enqueues two tasks', $addCode === ExitCode::OK && count($taskIds) === 2);

exec($env.$bin.' '.$tether.' task:start '.$taskIds[0].' --no-notify 2>&1', $s1, $startCode);
check('Task: start first task ok', $startCode === ExitCode::OK);

exec($env.$bin.' '.$tether.' task:start '.$taskIds[1].' --no-notify 2>&1', $s2, $blockedCode);
check('Task gate: second start blocked by active task (exit 3)', $blockedCode === \Tether\Commands\Task\TaskExitCode::BLOCKED_ACTIVE_TASK);

exec($env.$bin.' '.$tether.' task:set '.$taskIds[0].' pending --no-notify 2>&1', $s3, $setCode);
check('Task: set back to pending', $setCode === ExitCode::OK);

// Open communication (unread human message) must block starts with exit 4.
$store->mutate(function (array $data): array {
    $data['user_communications'][] = ['id' => 'block1', 'text' => 'hi', 'received_at' => gmdate('c'), 'read' => false, 'author' => 'human'];

    return $data;
});
exec($env.$bin.' '.$tether.' task:start '.$taskIds[1].' --no-notify 2>&1', $s4, $commsCode);
check('Task gate: start blocked by open communication (exit 4)', $commsCode === \Tether\Commands\Task\TaskExitCode::BLOCKED_OPEN_COMMUNICATION);

exec($env.$bin.' '.$tether.' task:start '.$taskIds[1].' --force --no-notify 2>&1', $s5, $forceCode);
check('Task gate: --force overrides', $forceCode === ExitCode::OK);

// ── Inbox hygiene: prune read messages + auto-remove answered questions ───
file_put_contents($tmpChannel, json_encode([
    'status' => 'awaiting_user',
    'user_communications' => [
        ['id' => 'u1', 'text' => 'unread', 'received_at' => gmdate('c'), 'read' => false, 'author' => 'human'],
        ['id' => 'r-old', 'text' => 'read long ago', 'received_at' => gmdate('c'), 'read' => true, 'read_at' => gmdate('c', time() - 3600), 'author' => 'human'],
        ['id' => 'r-fresh', 'text' => 'read just now', 'received_at' => gmdate('c'), 'read' => true, 'read_at' => gmdate('c'), 'author' => 'human'],
        ['id' => 'r-nostamp', 'text' => 'read, no read_at', 'received_at' => gmdate('c'), 'read' => true, 'author' => 'human'],
    ],
    'questions_for_user' => [
        ['id' => 7, 'question' => 'Pick one', 'recommendation' => 'a', 'asked_at' => gmdate('c'), 'options' => ['a) first', 'b) second']],
        ['id' => 8, 'question' => 'Free-form question, no options', 'recommendation' => '', 'asked_at' => gmdate('c')],
    ],
    'tasks' => [],
    'agents' => ['coder' => [], 'supervisor' => []],
]));

tether_prune_read(60);
$afterPrune = array_column($store->messages(), 'id');
check('Prune: expired read message dropped', ! in_array('r-old', $afterPrune, true));
check('Prune: unread + fresh-read kept', in_array('u1', $afterPrune, true) && in_array('r-fresh', $afterPrune, true));
$noStamp = null;
foreach ($store->messages() as $m) {
    if ($m['id'] === 'r-nostamp') {
        $noStamp = $m;
    }
}
check('Prune: read-without-stamp gets read_at (pruned next TTL)', $noStamp !== null && isset($noStamp['read_at']));

check('Question cleanup: typed "Q7: b" removes the question', tether_remove_questions_answered_by_text('Q7: b') === 1
    && array_column(tether_normalize_questions($store->read()['questions_for_user']), 'id') === [8]);
check('Question cleanup: free-form question left for the coder', tether_remove_questions_answered_by_text('Q8: whatever') === 0);
check('Question cleanup: unknown key is not an answer', tether_remove_questions_answered_by_text('Q8: z') === 0);
check('Question cleanup: remove by id', tether_remove_question('8') && tether_normalize_questions($store->read()['questions_for_user']) === []);
check('Question cleanup: removing a missing id is a no-op', tether_remove_question('8') === false);

// An unhonored @close request must survive pruning (it is read as part of
// handling, but poll:run still needs to find it to emit close_now).
$store->mutate(function (array $data): array {
    $data['user_communications'][] = ['id' => 'cl1', 'text' => '@close', 'received_at' => gmdate('c'), 'read' => true, 'read_at' => gmdate('c', time() - 3600), 'author' => 'human'];

    return $data;
});
tether_prune_read(-1);
check('Prune: unhonored @close survives', in_array('cl1', array_column($store->messages(), 'id'), true));
tether_mark_loop_closed();
tether_prune_read(-1);
check('Prune: honored @close ages out', ! in_array('cl1', array_column($store->messages(), 'id'), true));

// ── @close teardown: background daemons are stopped via the stop script ───
$stubMarker = sys_get_temp_dir().'/tether-test-stop-marker-'.getmypid();
$stubScript = sys_get_temp_dir().'/tether-test-stop-'.getmypid().'.sh';
@unlink($stubMarker);
file_put_contents($stubScript, "#!/usr/bin/env bash\ntouch ".escapeshellarg($stubMarker)."\nexit 0\n");
putenv('TETHER_STOP_SCRIPT='.$stubScript);
$_ENV['TETHER_STOP_SCRIPT'] = $stubScript;
check('Close teardown: stub stop script invoked and ok', tether_stop_background_processes() === true && is_file($stubMarker));
putenv('TETHER_STOP_SCRIPT='.$stubScript.'.missing');
$_ENV['TETHER_STOP_SCRIPT'] = $stubScript.'.missing';
check('Close teardown: missing stop script returns false', tether_stop_background_processes() === false);
putenv('TETHER_STOP_SCRIPT');
unset($_ENV['TETHER_STOP_SCRIPT']);
@unlink($stubMarker);
@unlink($stubScript);

// CLI inbox:mark-read must drop the handled message immediately (handled = gone).
exec($env.$bin.' '.$tether.' inbox:mark-read u1 2>&1', $markLines, $markCode);
$afterMark = array_column($store->messages(), 'id');
check('inbox:mark-read: message removed immediately', $markCode === ExitCode::OK && ! in_array('u1', $afterMark, true));
check('inbox:mark-read: no read entries linger', array_filter($store->messages(), static fn (array $m): bool => $m['read']) === []);

// poll:once must emit close_now WITH background_stopped=true after killing the
// background daemons through the (stubbed) stop script.
// Strict @close detection only a bare "@close"
// message is the command; sentences mentioning it must never arm a close.
check('@close strict: bare command detected', tether_is_close_command('@close')
    && tether_is_close_command(' @CLOSE! ')
    && tether_is_close_command('@close.'));
check('@close strict: sentences are NOT the command', ! tether_is_close_command('why didnt stop I didnt say @close?')
    && ! tether_is_close_command('all done @close')
    && ! tether_is_close_command('test the @close teardown')
    && ! tether_is_close_command('close'));
$store->mutate(function (array $data): array {
    $data['user_communications'][] = ['id' => 'cl-embed', 'text' => 'please test the @close teardown', 'received_at' => gmdate('c'), 'read' => true, 'read_at' => gmdate('c'), 'author' => 'human'];
    unset($data['close_request']);

    return $data;
});
check('@close strict: embedded mention does not arm a close request', tether_close_request($store->read() ?? []) === null);

$store->mutate(function (array $data): array {
    $data['user_communications'][] = ['id' => 'cl2', 'text' => '@close', 'received_at' => gmdate('c'), 'read' => true, 'read_at' => gmdate('c'), 'author' => 'human'];
    unset($data['close_request']);
    $data['tasks'] = [];
    $data['questions_for_user'] = [];
    // A due self-remind counts as actionable and would preempt the close check.
    $data['agents']['coder']['last_self_reminder_at'] = gmdate('c');

    return $data;
});
$stubScript2 = sys_get_temp_dir().'/tether-test-stop2-'.getmypid().'.sh';
file_put_contents($stubScript2, "#!/usr/bin/env bash\nexit 0\n");
$closeEnv = $env.'TETHER_STOP_SCRIPT='.escapeshellarg($stubScript2).' ';
exec($closeEnv.$bin.' '.$tether.' poll:once --no-heartbeat 2>/dev/null', $closeLines, $closeCode);
$closePayload = json_decode(implode("\n", $closeLines), true);
check('Close teardown: poll --once emits close_now + background_stopped', $closeCode === 4
    && is_array($closePayload)
    && ($closePayload['close_now'] ?? false) === true
    && ($closePayload['background_stopped'] ?? false) === true);
@unlink($stubScript2);

// ── Question options -> Telegram poll normalization ───────────────────────
check('Poll options: lettered strings keyed without a doubled letter', tether_question_options(['options' => ['a) first', 'b) second']])
    === [['key' => 'a', 'label' => 'first'], ['key' => 'b', 'label' => 'second']]);
check('Poll options: assoc map keys preserved', tether_question_options(['options' => ['x' => 'one', 'y' => 'two']])
    === [['key' => 'x', 'label' => 'one'], ['key' => 'y', 'label' => 'two']]);
check('Poll options: key/label objects pass through', tether_question_options(['options' => [['key' => 'a', 'label' => 'L1']]])
    === [['key' => 'a', 'label' => 'L1']]);
check('Poll options: none -> no poll', tether_question_options(['question' => 'free-form']) === []);
// Under TETHER_NO_TELEGRAM the send path must be a safe no-op (no crash, no state).
$store->mutate(function (array $data): array {
    $data['questions_for_user'] = [['id' => 'qp1', 'question' => 'Pick', 'recommendation' => 'a', 'asked_at' => gmdate('c'), 'options' => ['a) one', 'b) two']]];

    return $data;
});
check('Poll send: no-op without Telegram, no exception', tether_send_question_polls() === []);
$store->mutate(function (array $data): array {
    $data['questions_for_user'] = [];

    return $data;
});

// ── @tasks/@pending/@completed status commands (listener-answered) ─────────
check('@tasks: bare command detected', tether_is_tasks_command('@tasks')
    && tether_is_tasks_command(' @TASKS? ')
    && tether_is_tasks_command('@tasks!'));
check('@tasks: sentences are NOT the command', ! tether_is_tasks_command('add @tasks to the docs')
    && ! tether_is_tasks_command('@tasks are done')
    && ! tether_is_tasks_command('tasks'));
check('Status commands: scope detection', tether_status_command('@pending') === 'pending'
    && tether_status_command(' @COMPLETED! ') === 'completed'
    && tether_status_command('@tasks') === 'tasks'
    && tether_status_command('@pending tasks please') === null
    && tether_status_command('@done') === null);

$reportChannel = [
    'tasks' => [
        ['id' => 't-aaaa1111', 'description' => 'Active thing', 'status' => 'working'],
        ['id' => 't-bbbb2222', 'description' => 'Queued thing', 'status' => 'pending'],
    ],
];
$reportFinished = [
    ['id' => 't-cccc3333', 'description' => 'Done today', 'status' => 'completed', 'result' => 'shipped it', 'completed_at' => gmdate('c')],
    ['id' => 't-dddd4444', 'description' => 'Done yesterday', 'status' => 'completed', 'result' => 'old', 'completed_at' => gmdate('c', time() - 86400 * 2)],
];
$reportMessages = tether_tasks_report_messages($reportChannel, $reportFinished);
check('@tasks report: header + one message per task', count($reportMessages) === 4
    && $reportMessages[0] === 'Tasks report — 2 in queue, 1 completed today.');
check('@tasks report: queue tasks in checklist style', str_contains($reportMessages[1], 'Active thing (working)')
    && str_starts_with($reportMessages[1], "\u{2B1C}")
    && str_contains($reportMessages[2], 'Queued thing')
    && str_starts_with($reportMessages[2], "\u{2B1C}"));
check('@tasks report: completed-today ticked with result, older excluded', str_starts_with($reportMessages[3], "\u{2705}")
    && str_contains($reportMessages[3], 'Done today')
    && str_contains($reportMessages[3], 'Result: shipped it')
    && ! str_contains(implode("\n", $reportMessages), 'Done yesterday'));
check('@tasks report: empty state is header only', tether_tasks_report_messages(['tasks' => []], [])
    === ['Tasks report — 0 in queue, 0 completed today.']);
$pendingMessages = tether_tasks_report_messages($reportChannel, $reportFinished, null, 'pending');
check('@pending report: queue only', count($pendingMessages) === 3
    && $pendingMessages[0] === 'Pending tasks — 2 in queue.'
    && ! str_contains(implode("\n", $pendingMessages), 'Done today'));
$completedMessages = tether_tasks_report_messages($reportChannel, $reportFinished, null, 'completed');
check('@completed report: completed today only, with result', count($completedMessages) === 2
    && $completedMessages[0] === 'Completed today — 1 task(s).'
    && str_contains($completedMessages[1], 'Done today')
    && str_contains($completedMessages[1], 'Result: shipped it')
    && ! str_contains(implode("\n", $completedMessages), 'Active thing'));

// ── RoleContext credentials (TelegramClient's resolution layer) ───────────
putenv('TELEGRAM_COACH_BOT_TOKEN=test-token-123');
putenv('TELEGRAM_COACH_CHAT_ID=chat-456');
$_ENV['TELEGRAM_COACH_BOT_TOKEN'] = 'test-token-123';
$_ENV['TELEGRAM_COACH_CHAT_ID'] = 'chat-456';
$coach = \Tether\Services\Agent\RoleContext::current('coach');
$creds = $coach->telegramCredentials();
check('RoleContext: coach credentials resolve', $creds['token'] === 'test-token-123' && $creds['chat_id'] === 'chat-456');
check('RoleContext: role recorded', $coach->role === 'coach');
check('RoleContext: env channel override wins', $coach->channelFile === $tmpChannel);
check('RoleContext: registry lists all agents', array_keys(\Tether\Services\Agent\RoleContext::registry()) === ['coder', 'supervisor', 'coach']);

// ── Admin FileStore ───────────────────────────────────────────────────────
$adminRoot = sys_get_temp_dir().'/tether-admin-'.getmypid();
mkdir($adminRoot.'/docs', 0775, true);
file_put_contents($adminRoot.'/docs/a.md', "# a\n");
file_put_contents($adminRoot.'/docs/s.json', '{"x":1}');
file_put_contents($adminRoot.'/secret.txt', 'nope');
file_put_contents($tmpChannel, '{"tasks":[]}');
$fs = new \Tether\Services\Admin\FileStore($adminRoot);
check('FileStore: lists allowlist only', $fs->list() === ['tether.json', 'docs/a.md', 'docs/s.json']);
$denied = static function (callable $fn): bool {
    try {
        $fn();
    } catch (RuntimeException $e) {
        return true;
    }

    return false;
};
check('FileStore: rejects traversal', $denied(fn () => $fs->read('docs/../secret.txt')));
check('FileStore: rejects non-listed file', $denied(fn () => $fs->save('secret.txt', 'x')));
check('FileStore: rejects invalid JSON', $denied(fn () => $fs->save('docs/s.json', '{bad')));
check('FileStore: invalid JSON leaves file intact', $fs->read('docs/s.json') === '{"x":1}');
$fs->save('docs/a.md', "# changed\n");
check('FileStore: md round-trip', $fs->read('docs/a.md') === "# changed\n");
$fs->save('docs/s.json', '{"y":2}');
check('FileStore: json round-trip', $fs->read('docs/s.json') === '{"y":2}');
$fs->save('tether.json', '{"tasks":["t"]}');
check('FileStore: channel saved via lock', (json_decode(file_get_contents($tmpChannel), true)['tasks'] ?? null) === ['t']);
check('FileStore: channel invalid JSON rejected', $denied(fn () => $fs->save('tether.json', 'nope')));
array_map('unlink', glob($adminRoot.'/docs/*'));
unlink($adminRoot.'/secret.txt');
rmdir($adminRoot.'/docs');
rmdir($adminRoot);

check('admin:serve usage lists --notify', str_contains((new \Tether\Commands\Admin\ServeCommand())->usage(), '--notify'));

// ── Portability helpers ──────────────────────────────────────────────────
check('null redirect matches OS', tether_null_redirect() === (PHP_OS_FAMILY === 'Windows' ? '2>NUL' : '2>/dev/null'));
check('resolve_path: unix absolute kept', tether_resolve_path('/x/y') === '/x/y');
check('resolve_path: windows drive kept', tether_resolve_path('C:\\x\\y') === 'C:\\x\\y' && tether_resolve_path('D:/x') === 'D:/x');
check('resolve_path: relative prefixed', tether_resolve_path('a/b') === tether_root().'/a/b');
check('Listener offset: lower restarted ids are confirmed', \Tether\Services\Telegram\Listener::nextOffset(759042307, [['update_id' => 101610528], ['update_id' => 101610556]]) === 101610556);
check('Listener offset: empty batch keeps stored', \Tether\Services\Telegram\Listener::nextOffset(42, []) === 42);
check('Listener offset: normal advance', \Tether\Services\Telegram\Listener::nextOffset(10, [['update_id' => 11], ['update_id' => 12]]) === 12);

// admin:set-password writes a hashed login into an isolated TETHER_DIR.
$pwDir = sys_get_temp_dir().'/tether-pw-'.getmypid();
@mkdir($pwDir, 0775, true);
$pwEnv = 'TETHER_DIR='.escapeshellarg($pwDir).' TETHER_NO_TELEGRAM=1 ';
exec("printf '%s\\n' 'secret-pass-1' | {$pwEnv}{$bin} {$tether} admin:set-password alice 2>&1", $pwOut, $pwCode);
$pwCreds = json_decode((string) @file_get_contents($pwDir.'/runtime/admin-credentials.json'), true);
check('admin:set-password writes hashed login', $pwCode === ExitCode::OK && ($pwCreds['user'] ?? null) === 'alice'
    && password_verify('secret-pass-1', (string) ($pwCreds['hash'] ?? '')));
exec("printf '%s\\n' 'short' | {$pwEnv}{$bin} {$tether} admin:set-password alice 2>&1", $pwOut2, $pwCode2);
check('admin:set-password rejects short password', $pwCode2 === ExitCode::ERROR);
exec("printf '' | {$pwEnv}{$bin} {$tether} admin:set-password 2>&1", $pwOut3, $pwCode3);
check('admin:set-password needs a username', $pwCode3 === ExitCode::ERROR);
@unlink($pwDir.'/runtime/admin-credentials.json');
@rmdir($pwDir.'/runtime');
@rmdir($pwDir);
putenv('TETHER_PROJECT_RULES');
unset($_ENV['TETHER_PROJECT_RULES']);
check('rule files default to AGENTS.md', (tether_rule_files()['AGENTS.md'] ?? '') === tether_root().'/AGENTS.md');
putenv('TETHER_PROJECT_RULES=.cursor/rules/x.mdc');
$_ENV['TETHER_PROJECT_RULES'] = '.cursor/rules/x.mdc';
check('rule files honour TETHER_PROJECT_RULES', (tether_rule_files()['x.mdc'] ?? '') === tether_root().'/.cursor/rules/x.mdc');
putenv('TETHER_PROJECT_RULES');
unset($_ENV['TETHER_PROJECT_RULES']);

// ── system:preflight + tether_root resolution ────────────────────────────
$toolDir = dirname(__DIR__);
$pfBase = sys_get_temp_dir().'/tether-preflight-'.bin2hex(random_bytes(4));
mkdir($pfBase.'/empty', 0775, true);
mkdir($pfBase.'/proj', 0775, true);
symlink($toolDir, $pfBase.'/proj/.tether');
$cleanEnv = 'env -u TELEGRAM_BOT_TOKEN -u TELEGRAM_CHAT_ID -u TELEGRAM_SUPERVISOR_BOT_TOKEN -u TETHER_DIR ';

exec($cleanEnv.'TETHER_ROOT='.escapeshellarg($pfBase.'/empty').' '.$bin.' '.$tether.' system:preflight 2>&1', $pfBadLines, $pfBadCode);
$pfBad = implode("\n", $pfBadLines);
check('preflight: fails (exit 1) with empty root', $pfBadCode === 1);
check('preflight: reports token and chat id missing', str_contains($pfBad, 'TELEGRAM_BOT_TOKEN: missing') && str_contains($pfBad, 'TELEGRAM_CHAT_ID: missing') && str_contains($pfBad, '/.env'));

exec($cleanEnv.'TELEGRAM_BOT_TOKEN=secret-token-123 TELEGRAM_CHAT_ID=42 TETHER_ROOT='.escapeshellarg($pfBase.'/proj').' '.$bin.' '.$tether.' system:preflight --json 2>&1', $pfOkLines, $pfOkCode);
$pfOkRaw = implode("\n", $pfOkLines);
$pfOk = json_decode($pfOkRaw, true);
check('preflight: healthy exit 0 with env + .tether link', $pfOkCode === 0 && ($pfOk['healthy'] ?? false) === true && ($pfOk['mode'] ?? '') === 'installed');
check('preflight: never prints secret values', ! str_contains($pfOkRaw, 'secret-token-123') && ($pfOk['telegram_bot_token'] ?? '') === 'set');

$rootProbe = static function (string $libCopy) use ($bin): string {
    return trim((string) shell_exec('env -u TETHER_ROOT '.$bin.' -r '.escapeshellarg('require '.var_export($libCopy, true).'; echo tether_root();').' 2>/dev/null'));
};
foreach (['standalone' => 'any-loop-copy', 'installed' => '.tether', 'named' => 'tether', 'renamed' => 'agent-bridge'] as $label => $folder) {
    $dir = $pfBase.'/'.$label.'/'.$folder;
    mkdir($dir.'/src', 0775, true);
    copy($toolDir.'/src/lib.php', $dir.'/src/lib.php');
}
touch($pfBase.'/standalone/any-loop-copy/.env');
touch($pfBase.'/renamed/.env');
check('tether_root: standalone (.env in the tool folder) = tool dir', $rootProbe($pfBase.'/standalone/any-loop-copy/src/lib.php') === realpath($pfBase.'/standalone/any-loop-copy'));
check('tether_root: installed = parent of .tether', $rootProbe($pfBase.'/installed/.tether/src/lib.php') === realpath($pfBase.'/installed'));
check('tether_root: visible tether/ folder, no .env yet = parent', $rootProbe($pfBase.'/named/tether/src/lib.php') === realpath($pfBase.'/named'));
check('tether_root: any folder name, .env in parent = parent', $rootProbe($pfBase.'/renamed/agent-bridge/src/lib.php') === realpath($pfBase.'/renamed'));
$relProbe = trim((string) shell_exec('env -u TETHER_ROOT '.$bin.' -r '.escapeshellarg('require '.var_export($pfBase.'/renamed/agent-bridge/src/lib.php', true).'; echo tether_cli(), "|", tether_path("docs/boot.coder.md");').' 2>/dev/null'));
check('tether_cli/path follow the folder name', $relProbe === 'php agent-bridge/tether|agent-bridge/docs/boot.coder.md');
check('tether_root: TETHER_ROOT wins', trim((string) shell_exec('TETHER_ROOT='.escapeshellarg($pfBase.'/empty').' '.$bin.' -r '.escapeshellarg('require '.var_export($pfBase.'/installed/.tether/src/lib.php', true).'; echo tether_root();').' 2>/dev/null')) === realpath($pfBase.'/empty'));
exec('rm -rf '.escapeshellarg($pfBase));

// ── Fresh install: channel is created on first start/listen ─────────────
$freshChannel = sys_get_temp_dir().'/tether-fresh-'.getmypid().'/tether.json';
check('ensure_channel: creates a missing channel', tether_ensure_channel($freshChannel) === true
    && (json_decode((string) file_get_contents($freshChannel), true)['status'] ?? null) === 'idle');
check('ensure_channel: leaves an existing channel alone', tether_ensure_channel($freshChannel) === false);
exec('rm -rf '.escapeshellarg(dirname($freshChannel)));

// ── Listener heartbeat (doctor sees listeners in other containers) ──────
$hb = tether_listener_heartbeat_file('coach');
$hbBackup = is_file($hb) ? file_get_contents($hb) : null;
tether_listener_stamp('coach');
check('heartbeat: fresh stamp = alive', tether_listener_alive('coach') === true);
file_put_contents($hb, (string) (time() - 600));
check('heartbeat: stale stamp = not alive', tether_listener_alive('coach') === false);
$hbBackup === null ? @unlink($hb) : file_put_contents($hb, $hbBackup);

// ── Coder self-remind cadence ────────────────────────────────────────────
check('Self-remind: coder default is 60 min', tether_coder_self_remind_seconds() === 3600);
putenv('TETHER_CODER_SELF_REMIND_SECONDS=120');
$_ENV['TETHER_CODER_SELF_REMIND_SECONDS'] = '120';
check('Self-remind: env override', tether_coder_self_remind_seconds() === 120
    && tether_coder_self_remind_due(['agents' => ['coder' => ['last_self_reminder_at' => gmdate('c', time() - 60)]]]) === false
    && tether_coder_self_remind_due(['agents' => ['coder' => ['last_self_reminder_at' => gmdate('c', time() - 180)]]]) === true);
putenv('TETHER_CODER_SELF_REMIND_SECONDS');
unset($_ENV['TETHER_CODER_SELF_REMIND_SECONDS']);
check('Self-remind: anchor carries the rules itself', str_contains(tether_coder_self_remind_anchor_text(), 'NEVER exit the poll loop')
    && str_contains(tether_coder_self_remind_anchor_text(), 'TELEGRAM ONLY'));

// ── Daemons (cross-platform start/stop) ──────────────────────────────────
$psRows = [
    '  101 /usr/bin/php /p/.tether/tether system:listen',
    '  102 php /p/.tether/tether system:listen --role=coach',
    '  103 php .tether/tether system:auto-respond --interval=20',
    '  104 php .tether/tether poll:run',
    '  105 "C:\\php\\php.exe" "C:\\p\\.tether\\tether" system:listen',
    '  106 vim notes-about-tether-system:listen.txt',
    '  107 php /other/.tether/tether system:listen',
    '  108 "C:\\php\\php.exe" "C:\\p\\.tether\\tether" system:listen --role=coach',
    '  109 /bin/zsh -c cd /x && php /p/.tether/tether system:listen; echo done',
    'garbage line',
];
check('Daemons: parses pid + command lines', count(Daemons::parseProcessLines($psRows)) === 9);

$calls = [];
$fakeRunner = static function (string $cmd) use (&$calls, $psRows): array {
    $calls[] = $cmd;

    return str_starts_with($cmd, 'ps ') || str_starts_with($cmd, 'powershell') ? [0, $psRows] : [0, []];
};
$unix = new Daemons('/p/.tether', null, 'Darwin', $fakeRunner);
check('Daemons: matches this install\'s listeners + auto-respond, never poll:run, another project or a shell mentioning it', array_keys($unix->hostDaemons()) === [101, 102, 103]);
check('Daemons: main listeners exclude the coach', array_keys($unix->hostMainListeners()) === [101]);
check('Daemons: coach listeners only', array_keys($unix->hostCoachListeners()) === [102]);
check('Daemons: no container configured = not running', $unix->containerRunning() === false);
check('Daemons: unix spawn uses nohup + append log', str_starts_with($unix->spawnCommand(['system:listen'], '/p/.tether/logs/listen.log'), 'nohup ')
    && str_contains($unix->spawnCommand(['system:listen'], '/p/.tether/logs/listen.log'), ">> '/p/.tether/logs/listen.log' 2>&1 &"));

$win = new Daemons('c:\\P\\.tether', null, 'Windows', $fakeRunner);
$winSpawn = $win->spawnCommand(['system:listen', '--role=coach'], 'C:\\My Project\\.tether\\logs\\listen.log');
$decoded = mb_convert_encoding(base64_decode(substr($winSpawn, strrpos($winSpawn, ' ') + 1)), 'UTF-8', 'UTF-16LE');
check('Daemons: windows spawn is a hidden Start-Process (no bash)', str_starts_with($winSpawn, 'powershell -NoProfile -NonInteractive -EncodedCommand ')
    && str_contains($decoded, 'Start-Process -WindowStyle Hidden')
    && str_contains($decoded, "'system:listen','--role=coach'")
    && str_contains($decoded, "-RedirectStandardOutput 'C:\\My Project\\.tether\\logs\\listen.log.out'"));
$calls = [];
check('Daemons: windows scan via PowerShell, case-insensitive own path', array_keys($win->hostDaemons()) === [103, 105, 108]
    && str_starts_with($calls[0] ?? '', 'powershell'));
$calls = [];
$win->stopOnHost(true);
check('Daemons: windows stop uses taskkill on the coach pid only', count($calls) === 2 && str_starts_with($calls[1], 'taskkill /PID 108 '));

$withContainer = new Daemons('/p/.tether', 'tether-app', 'Linux', static fn (string $cmd): array => [0, ['other', 'tether-app']]);
check('Daemons: detects the named running container', $withContainer->containerRunning() === true);

// ── Summary ───────────────────────────────────────────────────────────────
@unlink($tmpChannel);
fwrite(STDOUT, "\n{$passed} passed, ".count($failures)." failed\n");
if ($failures !== []) {
    fwrite(STDOUT, 'Failed: '.implode('; ', $failures)."\n");
    exit(1);
}
exit(0);
