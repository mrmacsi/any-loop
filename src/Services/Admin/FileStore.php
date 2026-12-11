<?php

namespace Tether\Services\Admin;

use RuntimeException;

/**
 * Allowlisted file access for the admin page: docs/*.md, docs/*.json and the
 * live channel file. Nothing else is reachable (ids are matched against the
 * listing, never used as raw paths).
 */
final class FileStore
{
    public const CHANNEL = 'tether.json';

    public function __construct(private readonly string $root)
    {
    }

    /** @return list<string> editable ids */
    public function list(): array
    {
        $files = glob($this->root.'/docs/*.{md,json}', GLOB_BRACE) ?: [];
        $ids = array_map(static fn (string $f): string => 'docs/'.basename($f), $files);
        sort($ids);

        return [self::CHANNEL, ...$ids];
    }

    public function read(string $id): string
    {
        $path = $this->resolve($id);

        return (string) file_get_contents($path);
    }

    /** @throws RuntimeException on disallowed id, invalid JSON or write failure */
    public function save(string $id, string $content): void
    {
        $path = $this->resolve($id);

        if (str_ends_with($id, '.json')) {
            $decoded = json_decode($content, true);
            if (! is_array($decoded)) {
                throw new RuntimeException('Invalid JSON: '.json_last_error_msg());
            }
            if ($id === self::CHANNEL) {
                if (! tether_mutate_locked(static fn (array $data): array => $decoded)) {
                    throw new RuntimeException('Channel write failed');
                }

                return;
            }
        }

        $tmp = $path.'.tmp'.getmypid();
        if (file_put_contents($tmp, $content) === false || ! rename($tmp, $path)) {
            @unlink($tmp);
            throw new RuntimeException('Write failed');
        }
    }

    private function resolve(string $id): string
    {
        if (! in_array($id, $this->list(), true)) {
            throw new RuntimeException('File not allowed');
        }
        $path = $id === self::CHANNEL ? tether_channel() : realpath($this->root.'/'.$id);
        $base = realpath($this->root.'/docs');
        if ($path === false || ! is_file($path)
            || ($id !== self::CHANNEL && ! str_starts_with($path, $base.'/'))) {
            throw new RuntimeException('File not found');
        }

        return $path;
    }
}
