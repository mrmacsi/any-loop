<?php

namespace Tether\Services\Telegram;

use Tether\Services\Agent\RoleContext;

/**
 * OOP facade over the Telegram Bot API transport. Delegates to the proven
 * lib.php curl wrappers; gives commands/services one injectable client instead
 * of loose (token, chatId) tuples threaded through every call.
 */
final class TelegramClient
{
    private readonly string $token;

    private readonly string $chatId;

    public function __construct(?RoleContext $context = null)
    {
        $credentials = ($context ?? RoleContext::current())->telegramCredentials();
        $this->token = $credentials['token'];
        $this->chatId = $credentials['chat_id'];
    }

    public function sendText(string $text): bool
    {
        return tether_notify_text($text);
    }

    /** @return array<string, mixed> raw API response */
    public function sendPhoto(string $path, string $caption = ''): array
    {
        return tether_telegram_send_photo($this->token, $this->chatId, $path, $caption);
    }

    /** @return array<string, mixed> raw API response */
    public function sendDocument(string $path, string $caption = ''): array
    {
        return tether_telegram_send_document($this->token, $this->chatId, $path, $caption);
    }

    /** @return array<string, mixed> raw API response */
    public function call(string $method, array $params = [], int $timeout = 40): array
    {
        return tether_telegram_call($this->token, $method, $params, $timeout);
    }
}
