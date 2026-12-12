<?php

/**
 * Agent registry - the single home for "which agent am I and what do I use".
 *
 * Adding a new agent = adding ONE entry here (plus its env credentials).
 * Every command resolves bot credentials, channel file, and getUpdates offset
 * through Tether\Services\Agent\RoleContext, never from scattered env checks.
 *
 * Keys per agent:
 *   token_env / chat_env  env var names holding the bot token + chat id
 *   fallback_env          older env names still honoured (back-compat)
 *   channel               channel JSON file (relative to the tether folder)
 *   offset                getUpdates offset file, null when the agent has no
 *                         dedicated Telegram listener
 */
return [
    'coder' => [
        'token_env' => 'TELEGRAM_BOT_TOKEN',
        'chat_env' => 'TELEGRAM_CHAT_ID',
        'fallback_env' => [],
        'channel' => 'tether.json',
        'offset' => 'runtime/telegram_offset.txt',
    ],
    'supervisor' => [
        'token_env' => 'TELEGRAM_SUPERVISOR_BOT_TOKEN',
        'chat_env' => 'TELEGRAM_CHAT_ID',
        'fallback_env' => ['TELEGRAM_BOT_TOKEN'],
        'channel' => 'tether.json',
        'offset' => null,
    ],
    'coach' => [
        'token_env' => 'TELEGRAM_COACH_BOT_TOKEN',
        'chat_env' => 'TELEGRAM_COACH_CHAT_ID',
        'fallback_env' => [],
        'channel' => 'coach_channel.json',
        'offset' => 'runtime/telegram_offset_coach.txt',
    ],
];
