<?php

namespace Tether\Services\System;

/**
 * Finds, starts and stops the tether background daemons (Telegram listeners and
 * the auto-respond stand-in) on macOS, Linux and Windows, plus inside the app
 * container when TETHER_APP_CONTAINER names a running one. Pure PHP plus each
 * OS's own process tools, so no bash is needed to bootstrap or tear down.
 */
final class Daemons
{
    /**
     * The tether entry script (quoted or bare, captured) followed by a daemon
     * subcommand. Never matches poll:run.
     */
    private const DAEMON_REGEX = '/(?:"([^"]*tether(?:-go)?(?:\.exe)?)"|\'([^\']*tether(?:-go)?(?:\.exe)?)\'|(\S*tether(?:-go)?(?:\.exe)?))\s+system:(listen|auto-respond)\b/';

    private const LISTEN_REGEX = '/tether(?:-go)?(?:\.exe)?["\']?\s+system:listen\b/';

    private const COACH_MARKER = '--role=coach';

    /** @var callable(string): array{0: int, 1: list<string>} */
    private $runner;

    public function __construct(
        private readonly string $toolDir,
        private readonly ?string $container = null,
        private readonly string $os = PHP_OS_FAMILY,
        ?callable $runner = null,
    ) {
        $this->runner = $runner ?? static function (string $command): array {
            exec($command, $lines, $code);

            return [$code, $lines];
        };
    }

    public static function fromEnv(): self
    {
        $container = tether_env('TETHER_APP_CONTAINER');

        return new self(tether_dir(), $container !== null && $container !== '' ? $container : null);
    }

    public function isWindows(): bool
    {
        return $this->os === 'Windows';
    }

    /** Whether the configured app container exists and is running. */
    public function containerRunning(): bool
    {
        if ($this->container === null) {
            return false;
        }
        [$code, $lines] = $this->run('docker ps --format '.escapeshellarg('{{.Names}}').' '.$this->nullRedirect());

        return $code === 0 && in_array($this->container, array_map('trim', $lines), true);
    }

    /**
     * Host processes as pid => command line, filtered to tether daemons.
     *
     * @return array<int, string>
     */
    public function hostDaemons(): array
    {
        $found = [];
        foreach ($this->processList() as $pid => $args) {
            if ($pid !== getmypid() && self::runsPhp($args)
                && preg_match(self::DAEMON_REGEX, $args, $m) === 1 && $this->belongsHere($m[1] ?: ($m[2] ?: $m[3]))) {
                $found[$pid] = $args;
            }
        }

        return $found;
    }

    /**
     * Whether the process itself is PHP (php, php8.3, php.exe, ...). A shell or
     * editor whose arguments merely mention `tether system:listen` must never
     * count as a listener, or be stopped as one.
     */
    private static function runsPhp(string $args): bool
    {
        $args = ltrim($args);
        $exe = $args !== '' && $args[0] === '"'
            ? substr($args, 1, (int) strpos($args, '"', 1) - 1)
            : (string) strtok($args, ' ');

        return preg_match('/^(php[\d.]*|tether-go)(\.exe)?$/i', basename(str_replace('\\', '/', $exe))) === 1;
    }

    /** Absolute path of this install's CLI entry script. */
    public function entryPath(): string
    {
        $dir = realpath($this->toolDir) ?: $this->toolDir;

        return rtrim($dir, '/\\').($this->isWindows() ? '\\' : '/').'tether';
    }

    /**
     * Whether a daemon's entry script is this install's, so another project's
     * listener on the same machine is never mistaken for ours or stopped. A
     * relative entry (`php tether/tether ...`) cannot be tied to a project, so
     * it counts as ours, as it always did.
     */
    private function belongsHere(string $entry): bool
    {
        $absolute = str_starts_with($entry, '/') || str_starts_with($entry, '\\') || preg_match('#^[A-Za-z]:[\\\\/]#', $entry) === 1;
        if (! $absolute) {
            return true;
        }

        // The PHP entry or the Go binary (bin/tether-go) of this install.
        $sep = $this->isWindows() ? '\\' : '/';
        $base = substr($this->entryPath(), 0, -strlen('tether'));
        foreach ([$this->entryPath(), $base.'bin'.$sep.'tether-go', $base.'bin'.$sep.'tether-go.exe'] as $own) {
            if ($this->isWindows() ? strcasecmp(str_replace('/', '\\', $entry), $own) === 0 : $entry === $own) {
                return true;
            }
        }

        return false;
    }

    /** @return array<int, string> main (non-coach) listeners */
    public function hostMainListeners(): array
    {
        return array_filter(
            $this->hostDaemons(),
            static fn (string $args): bool => preg_match(self::LISTEN_REGEX, $args) === 1 && ! str_contains($args, self::COACH_MARKER),
        );
    }

    /** @return array<int, string> coach listeners */
    public function hostCoachListeners(): array
    {
        return array_filter(
            $this->hostDaemons(),
            static fn (string $args): bool => preg_match(self::LISTEN_REGEX, $args) === 1 && str_contains($args, self::COACH_MARKER),
        );
    }

    public function containerMainListenerRunning(): bool
    {
        return $this->containerHas("grep '[t]ether.*listen' | grep -vq -- '".self::COACH_MARKER."'");
    }

    public function containerCoachListenerRunning(): bool
    {
        return $this->containerHas("grep '[t]ether.*listen' | grep -q -- '".self::COACH_MARKER."'");
    }

    /**
     * Start a detached daemon on the host that outlives this process and the
     * agent's shell. Output is appended to $log.
     *
     * @param  list<string>  $args  tether CLI args, e.g. ['system:listen']
     * @param  array<string, string>  $env  extra environment for the child
     */
    public function spawnOnHost(array $args, string $log, array $env = []): bool
    {
        $command = $this->spawnCommand($args, $log);
        $childEnv = $env === [] ? null : array_merge(getenv(), $env);
        $process = proc_open($command, [['pipe', 'r'], ['pipe', 'w'], ['pipe', 'w']], $pipes, null, $childEnv);
        if (! is_resource($process)) {
            return false;
        }
        fclose($pipes[0]);
        stream_get_contents($pipes[1]);
        stream_get_contents($pipes[2]);
        fclose($pipes[1]);
        fclose($pipes[2]);

        return proc_close($process) === 0;
    }

    /**
     * The OS-specific detach command. Windows uses a hidden Start-Process so the
     * daemon is not tied to the agent's console; elsewhere nohup + `&`.
     *
     * @param  list<string>  $args
     */
    public function spawnCommand(array $args, string $log): string
    {
        $entry = $this->entryPath();
        if (! $this->isWindows()) {
            $argv = implode(' ', array_map('escapeshellarg', [PHP_BINARY, $entry, ...$args]));

            return 'nohup '.$argv.' >> '.escapeshellarg($log).' 2>&1 &';
        }

        $quote = static fn (string $s): string => "'".str_replace("'", "''", $s)."'";
        $argList = implode(',', array_map(
            static fn (string $a): string => $quote(str_contains($a, ' ') ? '"'.$a.'"' : $a),
            [$entry, ...$args],
        ));
        $script = 'Start-Process -WindowStyle Hidden -FilePath '.$quote(PHP_BINARY)
            .' -ArgumentList '.$argList
            .' -RedirectStandardOutput '.$quote($log.'.out')
            .' -RedirectStandardError '.$quote($log.'.err');

        return 'powershell -NoProfile -NonInteractive -EncodedCommand '.$this->encodePowerShell($script);
    }

    /** @param  list<string>  $args  tether CLI args run in the container */
    public function spawnInContainer(array $args, array $env = []): bool
    {
        $prefix = '';
        if ($env !== []) {
            $pairs = [];
            foreach ($env as $key => $value) {
                $pairs[] = escapeshellarg($key.'='.$value);
            }
            $prefix = 'env '.implode(' ', $pairs).' ';
        }
        $argv = implode(' ', array_map('escapeshellarg', $args));
        [$code] = $this->run('docker exec -d '.escapeshellarg((string) $this->container).' '.$prefix.tether_cli().' '.$argv);

        return $code === 0;
    }

    /**
     * Stop host daemons. $coachOnly limits it to coach listeners; otherwise every
     * listener and auto-respond daemon (never poll:run, which calls this).
     *
     * @return list<int> stopped pids
     */
    public function stopOnHost(bool $coachOnly = false): array
    {
        $targets = $coachOnly ? $this->hostCoachListeners() : $this->hostDaemons();
        $stopped = [];
        foreach (array_keys($targets) as $pid) {
            if ($this->kill($pid)) {
                $stopped[] = $pid;
            }
        }

        return $stopped;
    }

    public function stopInContainer(bool $coachOnly = false): bool
    {
        $pattern = $coachOnly ? 'tether.*listen.*'.self::COACH_MARKER : 'tether.*(listen|auto-respond)';
        [$code] = $this->run('docker exec '.escapeshellarg((string) $this->container)
            .' bash -lc '.escapeshellarg("pkill -f '".$pattern."'").' '.$this->nullRedirect());

        return $code === 0;
    }

    /**
     * Every host process as pid => full command line.
     *
     * @return array<int, string>
     */
    public function processList(): array
    {
        if ($this->isWindows()) {
            $script = 'Get-CimInstance Win32_Process | ForEach-Object { "$($_.ProcessId) $($_.CommandLine)" }';
            [, $lines] = $this->run('powershell -NoProfile -NonInteractive -EncodedCommand '.$this->encodePowerShell($script));
        } else {
            [, $lines] = $this->run('ps -eo pid=,args= '.$this->nullRedirect());
        }

        return self::parseProcessLines($lines);
    }

    /**
     * @param  list<string>  $lines  "<pid> <command line>" rows
     * @return array<int, string>
     */
    public static function parseProcessLines(array $lines): array
    {
        $out = [];
        foreach ($lines as $line) {
            if (preg_match('/^\s*(\d+)\s+(.+)$/', $line, $m) === 1) {
                $out[(int) $m[1]] = trim($m[2]);
            }
        }

        return $out;
    }

    private function kill(int $pid): bool
    {
        if ($this->isWindows()) {
            [$code] = $this->run('taskkill /PID '.$pid.' /T /F '.$this->nullRedirect());

            return $code === 0;
        }
        if (function_exists('posix_kill')) {
            return posix_kill($pid, 15);
        }
        [$code] = $this->run('kill '.$pid.' '.$this->nullRedirect());

        return $code === 0;
    }

    private function containerHas(string $filter): bool
    {
        if ($this->container === null) {
            return false;
        }
        [$code] = $this->run('docker exec '.escapeshellarg($this->container)
            .' bash -lc '.escapeshellarg('ps -eo args | '.$filter).' '.$this->nullRedirect());

        return $code === 0;
    }

    private function encodePowerShell(string $script): string
    {
        return base64_encode(mb_convert_encoding($script, 'UTF-16LE', 'UTF-8'));
    }

    private function nullRedirect(): string
    {
        return $this->isWindows() ? '2>NUL' : '2>/dev/null';
    }

    /** @return array{0: int, 1: list<string>} */
    private function run(string $command): array
    {
        return ($this->runner)($command);
    }
}
