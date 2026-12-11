<?php

namespace Tether\Commands\System;

use Tether\Console\Command;
use Tether\Console\Input;
use Tether\Console\Output;
use Tether\Services\System\Daemons;

/**
 * Teardown, identical on macOS, Linux and Windows: stop every tether background
 * daemon (Telegram listeners + auto-respond) in the app container and on the
 * host, then verify. `--coach` stops only the coach listener. Never matches
 * poll:run, so the poll loop can call this on @close without killing itself.
 *
 * Exit codes: 0 = nothing left running, 1 = a host daemon survived.
 */
final class StopCommand extends Command
{
    public function name(): string
    {
        return 'system:stop';
    }

    public function description(): string
    {
        return 'Teardown (any OS): stop the listeners + auto-respond (container and host) and verify. [--coach]';
    }

    public function usage(): string
    {
        return 'php .tether/tether system:stop [--coach]';
    }

    public function handle(Input $input, Output $output): int
    {
        $coachOnly = $input->hasFlag('coach');
        $daemons = Daemons::fromEnv();

        $output->line($coachOnly ? '== Tether stop (coach only) ==' : '== Tether stop ==');

        if ($daemons->containerRunning()) {
            $output->line($daemons->stopInContainer($coachOnly)
                ? 'Stopped daemon(s) in the container.'
                : 'No container daemon was running.');
        }

        $stopped = $daemons->stopOnHost($coachOnly);
        $output->line($stopped === [] ? 'No host daemon was running.' : 'Stopped host daemon(s): PID '.implode(', ', $stopped).'.');

        $legacyPid = tether_dir().'/runtime/coach_listener.pid';
        if (is_file($legacyPid)) {
            @unlink($legacyPid);
        }

        // Give killed processes a moment to exit before verifying.
        usleep(300_000);
        $left = $coachOnly ? $daemons->hostCoachListeners() : $daemons->hostDaemons();
        $output->line('host: '.($left === [] ? 'stopped' : 'still running (PID '.implode(', ', array_keys($left)).')'));

        return $left === [] ? 0 : 1;
    }
}
