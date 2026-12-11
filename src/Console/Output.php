<?php

namespace Tether\Console;

/**
 * One place for STDOUT/STDERR/JSON rendering - ends the ten copies of
 * json_encode(...JSON_PRETTY_PRINT|JSON_UNESCAPED_SLASHES|JSON_UNESCAPED_UNICODE).
 */
final class Output
{
    private const JSON_FLAGS = JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE;

    public function line(string $text = ''): void
    {
        fwrite(STDOUT, $text.PHP_EOL);
    }

    public function error(string $text): void
    {
        fwrite(STDERR, $text.PHP_EOL);
    }

    public function json(mixed $payload, bool $pretty = true): void
    {
        $flags = self::JSON_FLAGS | ($pretty ? JSON_PRETTY_PRINT : 0);
        fwrite(STDOUT, json_encode($payload, $flags).PHP_EOL);
    }
}
