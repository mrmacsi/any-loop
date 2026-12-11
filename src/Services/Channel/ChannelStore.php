<?php

namespace Tether\Services\Channel;

/**
 * The one gateway to the channel JSON: locked reads and mutations. Wraps the
 * proven lib.php primitives (tether_read / tether_mutate_locked) so the locking
 * behavior - and its safety guarantees against the Telegram listener - is
 * unchanged.
 */
final class ChannelStore
{
    /** @return array<string, mixed>|null null = missing or unparseable (user mid-edit) */
    public function read(): ?array
    {
        return tether_read();
    }

    /**
     * Apply $mutator to the channel under an exclusive lock.
     *
     * @param  callable(array): array  $mutator
     */
    public function mutate(callable $mutator): bool
    {
        return tether_mutate_locked($mutator);
    }

    /** @return list<array<string, mixed>> normalized user_communications */
    public function messages(?array $data = null): array
    {
        $data ??= $this->read() ?? [];

        return tether_normalize_messages($data['user_communications'] ?? []);
    }

    /** @return list<array<string, mixed>> unread messages only */
    public function unreadMessages(?array $data = null): array
    {
        return array_values(array_filter(
            $this->messages($data),
            static fn (array $message): bool => ! $message['read'],
        ));
    }

    /** @param list<string>|null $ids null = mark ALL unread as read */
    public function markRead(?array $ids): bool
    {
        return tether_mark_read($ids);
    }

    /**
     * Append one inbound message to user_communications - the same primitive
     * the Telegram listener uses, so a CLI-injected message is structurally
     * identical (id/text/received_at/read/author, deduped, capped).
     */
    public function appendMessage(string $id, string $text, ?string $image = null, string $author = 'human'): bool
    {
        return tether_append_message($id, $text, $image, $author);
    }
}
