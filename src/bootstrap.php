<?php

/**
 * Tether bootstrap: PSR-4 autoloader for the Tether\ namespace (src/) plus the
 * legacy function library. Zero Composer dependency - drop-in like the rest of
 * the folder. lib.php stays loaded because services delegate to its battle-
 * tested primitives (locking, Telegram transport) during the migration.
 */
spl_autoload_register(static function (string $class): void {
    if (! str_starts_with($class, 'Tether\\')) {
        return;
    }
    $path = __DIR__.'/'.str_replace('\\', '/', substr($class, 7)).'.php';
    if (is_file($path)) {
        require_once $path;
    }
});

require_once __DIR__.'/lib.php';
