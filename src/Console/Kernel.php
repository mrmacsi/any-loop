<?php

namespace Tether\Console;

use Throwable;

/**
 * Dispatcher only. The command registry lives in config/commands.php so adding
 * a command never touches this file. Commands are instantiated lazily - only
 * the one being run (plus all of them for `list`).
 */
final class Kernel
{
    /** @var array<string, array{0: class-string<Command>, 1?: string}> */
    private array $map;

    private function __construct(array $map)
    {
        $this->map = $map;
    }

    public static function boot(): self
    {
        return new self(require dirname(__DIR__, 2).'/config/commands.php');
    }

    /** @param list<string> $argv argv without the script name */
    public function run(array $argv): int
    {
        $output = new Output;
        $name = $argv[0] ?? 'list';

        // Top-level `--help`/`-h`/`help` all mean "show me everything".
        if (in_array($name, ['--help', '-h', 'help'], true)) {
            $name = 'list';
        }

        if ($name === 'list') {
            $this->printList($output);

            return ExitCode::OK;
        }

        if (! isset($this->map[$name])) {
            $output->error("Unknown command: {$name}. Run `php .tether/tether list`.");

            return ExitCode::ERROR;
        }

        $command = $this->make($name);
        $input = new Input(array_slice($argv, 1));

        if ($input->hasFlag('help')) {
            $output->line($command->name().' - '.$command->description());
            $output->line('Usage: '.$command->usage());

            return ExitCode::OK;
        }

        // Single catch point: every uncaught command exception becomes a clean
        // one-line STDERR message + ExitCode::ERROR instead of a per-command
        // patchwork of error styles.
        try {
            return $command->handle($input, $output);
        } catch (Throwable $e) {
            $output->error($command->name().' failed: '.$e->getMessage());

            return ExitCode::ERROR;
        }
    }

    private function make(string $name): Command
    {
        [$class, $arg] = $this->map[$name] + [1 => null];

        return $arg === null ? new $class : new $class($arg);
    }

    private function printList(Output $output): void
    {
        $output->line('Tether CLI - php .tether/tether <command> [args] (--help per command)');
        $output->line('');

        $grouped = [];
        foreach (array_keys($this->map) as $name) {
            $grouped[explode(':', $name)[0]][] = $this->make($name);
        }
        ksort($grouped);

        foreach ($grouped as $group => $commands) {
            $output->line(strtoupper($group));
            foreach ($commands as $command) {
                $output->line(sprintf('  %-24s %s', $command->name(), $command->description()));
            }
            $output->line('');
        }
    }
}
