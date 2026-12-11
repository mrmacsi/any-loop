<?php

namespace Tether\Services\Poll;

use Tether\Services\Channel\ChannelStore;

/**
 * The coder poll loop, native src/ port of the retired old/poll.php. The loop
 * is encapsulated so the agent never writes a grep/sleep loop: the blocking
 * mode owns the full tiered cadence internally and returns only when
 * actionable; --once performs a single check for callers driving their own
 * cadence (who must then wait with AwaitShell, never Shell sleep).
 *
 * Tiers (match coder-polling.md): 30000ms for cycles 1-20, 60000ms for 21-100,
 * hard cap at 100 cycles. The blocking loop wakes early (within ~1s) when the
 * channel file changes, so replies are picked up almost immediately.
 *
 * Every result is a self-describing payload + exit code:
 *   0 = ACT NOW — an unread message, OR a pending task while idle (coach-
 *   delegated work is surfaced here, since task:add creates no unread
 *   message), OR a due self-remind (re-read boot.coder.md, keep polling);
 *   2 = nothing to do (blocking never returns this; --once: wait next_wait_ms
 *   then re-poll); 3 = idle cap (re-read boot.coder.md and wait for the
 *   human; do NOT exit); 4 = CLOSE NOW (`close_now: true`) — the human sent
 *   @close and every task/message/question is finished, so send one final
 *   notify and END the loop. This is the ONLY sanctioned self-termination
 *   besides an explicit "stop". On close the service has ALREADY killed the
 *   tether background daemons (Telegram listeners + auto-respond, container
 *   and host) via system:stop's logic so nothing triggers after close;
 *   `background_stopped` reports whether that teardown succeeded (false =
 *   run `php .tether/tether system:stop` manually before ending the loop).
 */
final class PollService
{
    public const TIER1_CYCLES = 20;

    public const TIER1_MS = 30000;

    public const TIER2_MS = 60000;

    public const MAX_CYCLES = 100;

    /** mtime poll granularity (ms) for early wake */
    public const WAKE_SLICE_MS = 1000;

    public function __construct(private readonly ChannelStore $store = new ChannelStore) {}

    /** Tier-appropriate wait (ms) for the given 1-based cycle number. */
    public function waitMs(int $cycle): int
    {
        return $cycle <= self::TIER1_CYCLES ? self::TIER1_MS : self::TIER2_MS;
    }

    /**
     * DEFAULT blocking loop: own the full tiered cadence internally and return
     * only when actionable, at the idle cap, or on a satisfied @close.
     *
     * @return array{payload: array<string,mixed>, code: int}
     */
    public function runBlocking(int $maxCycles = self::MAX_CYCLES, bool $heartbeat = true): array
    {
        for ($cycle = 1; $cycle <= $maxCycles; $cycle++) {
            $unread = $this->unread();
            if ($unread === null) {
                // Channel mid-edit: short wait, retry without burning a tier cycle.
                usleep(self::WAKE_SLICE_MS * 1000);
                $cycle--;

                continue;
            }
            // Actionable = an unread message, OR a pending task while the coder
            // is idle (free to start it). Pending tasks are only a wake reason
            // when status is idle so an open question (awaiting_user) or an
            // in-flight task (working) never busy-loops on a task that cannot
            // be started yet.
            $pending = $this->pendingTasks();
            $idleNow = $this->channelStatus() === 'idle';
            if ($unread !== [] || ($pending !== [] && $idleNow)) {
                return $this->result([
                    'has_unread' => $unread !== [],
                    'unread_count' => count($unread),
                    'messages' => $unread,
                    'has_pending_tasks' => $pending !== [],
                    'pending_tasks' => array_column($pending, 'id'),
                    'cycle' => $cycle,
                    'next_wait_ms' => $this->waitMs($cycle + 1),
                    'idle_capped' => false,
                ], 0);
            }
            // @close: the human asked to end the loop once everything is
            // finished. Checked only when nothing is actionable (above), so a
            // queued task or fresh message always wins over closing.
            $close = $this->closeIfReady($cycle);
            if ($close !== null) {
                return $close;
            }
            if ($heartbeat) {
                $this->heartbeat();
            }
            // Periodic self-anchor: every ~TETHER_CODER_SELF_REMIND_SECONDS, RETURN
            // with the rules anchor so the coder confirms it must keep polling.
            // Context summarization can make the coder forget it is in the
            // loop, so we force a re-anchor on a throttle even when idle.
            $data = $this->store->read();
            if ($data !== null && tether_coder_self_remind_due($data)) {
                tether_mark_coder_self_reminded();

                return $this->result([
                    'has_unread' => false,
                    'unread_count' => 0,
                    'messages' => [],
                    'has_pending_tasks' => $pending !== [],
                    'pending_tasks' => array_column($pending, 'id'),
                    'cycle' => $cycle,
                    'next_wait_ms' => $this->waitMs($cycle + 1),
                    'idle_capped' => false,
                    'self_remind' => true,
                    'self_remind_anchor' => tether_coder_self_remind_anchor_text(),
                ], 0);
            }
            // Wait the tier interval, waking early if the channel changes.
            // Capture mtime AFTER the heartbeat write so our own write does
            // not trigger a wake.
            $this->waitWithWake($this->waitMs($cycle), $this->channelMtime());
        }

        // Idle cap: do NOT exit. Surface the cap AND re-anchor so even a
        // summarized coder re-reads boot.coder.md and waits instead of stopping.
        tether_mark_coder_self_reminded();
        $pending = $this->pendingTasks();

        return $this->result([
            'has_unread' => false,
            'unread_count' => 0,
            'messages' => [],
            'has_pending_tasks' => $pending !== [],
            'pending_tasks' => array_column($pending, 'id'),
            'cycle' => $maxCycles,
            'next_wait_ms' => $this->waitMs($maxCycles + 1),
            'idle_capped' => true,
            'self_remind' => true,
            'self_remind_anchor' => tether_coder_self_remind_anchor_text(),
        ], 3);
    }

    /**
     * SINGLE CYCLE (--once): one check + heartbeat, then return immediately.
     *
     * @return array{payload: array<string,mixed>, code: int}
     */
    public function once(int $cycle = 1, int $maxCycles = self::MAX_CYCLES, bool $heartbeat = true): array
    {
        $unread = $this->unread();
        if ($unread === null) {
            return $this->result([
                'ok' => false,
                'error' => 'channel missing or unparseable (user may be mid-edit)',
                'has_unread' => false,
                'unread_count' => 0,
                'messages' => [],
                'cycle' => $cycle,
                'next_wait_ms' => self::TIER1_MS,
                'idle_capped' => false,
            ], 2);
        }

        if ($unread === [] && $heartbeat) {
            $this->heartbeat();
        }

        // Coder self-anchor (throttled): when due, flag it so the caller
        // re-reads boot.coder.md this cycle. Actionable so the agent re-anchors.
        $selfRemind = false;
        $data = $this->store->read();
        if ($data !== null && tether_coder_self_remind_due($data)) {
            $selfRemind = true;
            tether_mark_coder_self_reminded();
        }

        $idleCapped = $cycle >= $maxCycles;
        $hasUnread = $unread !== [];
        $pending = $this->pendingTasks();
        // A pending task counts as actionable only when the coder is idle (free
        // to start it) — mirrors the blocking loop so awaiting_user/working
        // never falsely trips.
        $pendingActionable = $pending !== [] && $this->channelStatus() === 'idle';
        $actionable = $hasUnread || $pendingActionable || $selfRemind;

        if (! $actionable) {
            $close = $this->closeIfReady($cycle);
            if ($close !== null) {
                return $close;
            }
        }

        $payload = [
            'has_unread' => $hasUnread,
            'unread_count' => count($unread),
            'messages' => $unread,
            'has_pending_tasks' => $pending !== [],
            'pending_tasks' => array_column($pending, 'id'),
            'cycle' => $cycle,
            'next_wait_ms' => $this->waitMs($cycle + 1),
            'idle_capped' => $idleCapped,
            'self_remind' => $selfRemind,
        ];
        if ($selfRemind) {
            $payload['self_remind_anchor'] = tether_coder_self_remind_anchor_text();
        }

        return $this->result($payload, $actionable ? 0 : ($idleCapped ? 3 : 2));
    }

    /**
     * When a satisfied @close exists: consume it, kill the background daemons
     * (listeners + auto-respond) so nothing triggers after close, and build
     * the close_now result. Null when closing is not (yet) allowed.
     *
     * @return array{payload: array<string,mixed>, code: int}|null
     */
    private function closeIfReady(int $cycle): ?array
    {
        $data = $this->store->read();
        if ($data === null || ! tether_close_ready($data)) {
            return null;
        }

        tether_mark_loop_closed();
        $backgroundStopped = tether_stop_background_processes();

        return $this->result([
            'has_unread' => false,
            'unread_count' => 0,
            'messages' => [],
            'has_pending_tasks' => false,
            'pending_tasks' => [],
            'cycle' => $cycle,
            'next_wait_ms' => 0,
            'idle_capped' => false,
            'close_now' => true,
            'background_stopped' => $backgroundStopped,
        ], 4);
    }

    /**
     * Read current unread messages (normalized), or null if the channel is
     * missing or unparseable (user likely mid-edit).
     *
     * @return list<array<string,mixed>>|null
     */
    private function unread(): ?array
    {
        $data = $this->store->read();

        return $data === null ? null : $this->store->unreadMessages($data);
    }

    /**
     * Pending tasks in the channel (status === 'pending'). The coder loop
     * reacts to these as well as unread messages, so work DELEGATED by the
     * coach (queued via task:add, which does NOT create an unread message) is
     * never missed.
     *
     * @return list<array{id: mixed, description: string}>
     */
    private function pendingTasks(): array
    {
        $data = $this->store->read();
        if ($data === null || ! isset($data['tasks']) || ! is_array($data['tasks'])) {
            return [];
        }
        $pending = [];
        foreach ($data['tasks'] as $task) {
            if (is_array($task) && ($task['status'] ?? '') === 'pending') {
                $pending[] = [
                    'id' => $task['id'] ?? null,
                    'description' => (string) ($task['description'] ?? ''),
                ];
            }
        }

        return $pending;
    }

    /** Current channel `status` field (e.g. working, awaiting_user), or null. */
    private function channelStatus(): ?string
    {
        $data = $this->store->read();

        return $data === null || ! isset($data['status']) ? null : (string) $data['status'];
    }

    /**
     * Update the coder heartbeat (agents.coder.last_seen) without clobbering
     * other agents (e.g. the supervisor heartbeat). Uses the same locked
     * updater as every other writer.
     */
    private function heartbeat(): void
    {
        $this->store->mutate(function (array $data): array {
            if (! isset($data['agents']) || ! is_array($data['agents'])) {
                $data['agents'] = [];
            }
            if (! isset($data['agents']['coder']) || ! is_array($data['agents']['coder'])) {
                $data['agents']['coder'] = [];
            }
            $data['agents']['coder']['last_seen'] = gmdate('c');

            return $data;
        });
    }

    /** Current channel mtime (or 0 if missing); used for early wake-up. */
    private function channelMtime(): int
    {
        $path = tether_channel();
        clearstatcache(true, $path);

        return is_file($path) ? (int) filemtime($path) : 0;
    }

    /**
     * Sleep up to $waitMs, but wake early (within ~1s) if the channel file
     * changes relative to $baseMtime. Responsive without busy-waiting.
     */
    private function waitWithWake(int $waitMs, int $baseMtime): void
    {
        $remaining = $waitMs;
        while ($remaining > 0) {
            $slice = min(self::WAKE_SLICE_MS, $remaining);
            usleep($slice * 1000);
            $remaining -= $slice;
            if ($this->channelMtime() !== $baseMtime) {
                return; // channel changed; re-check immediately
            }
        }
    }

    /**
     * Wrap a payload with the shared defaults (`ok`, `channel_status`).
     *
     * @param  array<string,mixed>  $payload
     * @return array{payload: array<string,mixed>, code: int}
     */
    private function result(array $payload, int $code): array
    {
        $payload = ['ok' => true, ...$payload];
        if (! array_key_exists('channel_status', $payload)) {
            $payload['channel_status'] = $this->channelStatus();
        }

        return ['payload' => $payload, 'code' => $code];
    }
}
