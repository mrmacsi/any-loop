<?php

namespace Tether\Console;

/**
 * Unified argv parser - replaces the hand-rolled loops in task.php/comms.php
 * and the assorted getopt() conventions everywhere else.
 *
 * Grammar: positionals mixed with --flag and --flag=value in any order.
 */
final class Input
{
    /** @var list<string> */
    private array $positionals = [];

    /** @var array<string, string|true> */
    private array $flags = [];

    /** @param list<string> $argv arguments AFTER the command name */
    public function __construct(array $argv)
    {
        foreach ($argv as $arg) {
            if (str_starts_with($arg, '--')) {
                $body = substr($arg, 2);
                if (str_contains($body, '=')) {
                    [$key, $value] = explode('=', $body, 2);
                    $this->flags[$key] = $value;
                } else {
                    $this->flags[$body] = true;
                }
            } else {
                $this->positionals[] = $arg;
            }
        }
    }

    /** @return list<string> */
    public function positionals(): array
    {
        return $this->positionals;
    }

    public function positional(int $index, ?string $default = null): ?string
    {
        return $this->positionals[$index] ?? $default;
    }

    public function hasFlag(string $name): bool
    {
        return array_key_exists($name, $this->flags);
    }

    public function flag(string $name, ?string $default = null): ?string
    {
        $value = $this->flags[$name] ?? null;
        if ($value === null) {
            return $default;
        }

        return $value === true ? '' : (string) $value;
    }

    /** @return array<string, string|true> */
    public function flags(): array
    {
        return $this->flags;
    }

    /** Comma lists and repeated positionals both work: "a,b c" -> [a, b, c]. */
    public function idList(): array
    {
        $ids = [];
        foreach ($this->positionals as $positional) {
            foreach (explode(',', $positional) as $id) {
                $id = trim($id);
                if ($id !== '') {
                    $ids[] = $id;
                }
            }
        }

        return array_values(array_unique($ids));
    }

    public function stdin(): string
    {
        return (string) stream_get_contents(STDIN);
    }

    /** Rebuild an argv array (for delegation to a legacy script). */
    public function toArgv(): array
    {
        $argv = $this->positionals;
        foreach ($this->flags as $key => $value) {
            $argv[] = $value === true ? "--{$key}" : "--{$key}={$value}";
        }

        return $argv;
    }
}
