<?php

namespace Tether\Services\Agent;

use RuntimeException;

/**
 * Resolves the current agent's identity: role name, Telegram credentials,
 * channel file, and offset file. Wraps the legacy env conventions (TETHER_ROLE,
 * TETHER_CHANNEL_FILE, TETHER_OFFSET_FILE) so existing setups keep working, and
 * layers the config/agents.php registry on top for new agents.
 */
final class RoleContext
{
    private function __construct(
        public readonly string $role,
        public readonly string $channelFile,
        public readonly ?string $offsetFile,
    ) {}

    public static function current(?string $roleOverride = null): self
    {
        $role = $roleOverride ?? tether_role();
        $config = self::registry()[$role] ?? null;

        // Env overrides always win (isolated windows point at their own files).
        $channel = tether_env('TETHER_CHANNEL_FILE');
        if ($channel === null) {
            $channel = $config !== null
                ? dirname(__DIR__, 3).'/'.$config['channel']
                : tether_channel();
        } else {
            $channel = tether_resolve_path($channel);
        }

        $offset = tether_env('TETHER_OFFSET_FILE');
        if ($offset === null) {
            $offset = ($config !== null && $config['offset'] !== null)
                ? dirname(__DIR__, 3).'/'.$config['offset']
                : null;
        } else {
            $offset = tether_resolve_path($offset);
        }

        return new self($role, $channel, $offset);
    }

    /** @return array{token: string, chat_id: string} */
    public function telegramCredentials(): array
    {
        // Delegates to the legacy resolver, which already handles per-role
        // token/chat env names and their fallbacks.
        $credentials = tether_telegram_credentials($this->role);
        if (! isset($credentials['bot_token'], $credentials['chat_id'])) {
            throw new RuntimeException("No Telegram credentials for role '{$this->role}'.");
        }

        return ['token' => (string) $credentials['bot_token'], 'chat_id' => (string) $credentials['chat_id']];
    }

    /** @return array<string, array<string, mixed>> */
    public static function registry(): array
    {
        static $registry = null;
        if ($registry === null) {
            $file = dirname(__DIR__, 3).'/config/agents.php';
            $registry = is_file($file) ? require $file : [];
        }

        return $registry;
    }
}
