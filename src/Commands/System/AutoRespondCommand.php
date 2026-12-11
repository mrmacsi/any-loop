<?php

namespace Tether\Commands\System;

use Tether\Console\Command;
use Tether\Console\ExitCode;
use Tether\Console\Input;
use Tether\Console\Output;
use Tether\Services\Agent\AutoResponder;

/**
 * Named auto-RESPOND (not auto-answer) to avoid confusion with sup:answer,
 * which is the supervisor answering ONE question deliberately; this is the
 * stand-in daemon that responds to everything while the human is away.
 */
final class AutoRespondCommand extends Command
{
    public function name(): string
    {
        return 'system:auto-respond';
    }

    public function description(): string
    {
        return 'Stand-in supervisor daemon: auto-responds to open questions while the human is away.';
    }

    public function usage(): string
    {
        return 'php .tether/tether system:auto-respond [--once] [--interval=20]';
    }

    public function handle(Input $input, Output $output): int
    {
        $responder = new AutoResponder;
        $interval = AutoResponder::DEFAULT_INTERVAL;
        $flag = $input->flag('interval');
        if ($flag !== null && ctype_digit($flag)) {
            $interval = max(1, (int) $flag);
        }

        if ($input->hasFlag('once')) {
            $result = $responder->runOnce();
            if ($result < 0) {
                $output->error('tether.json missing or unparseable.');

                return ExitCode::ERROR;
            }
            $output->line('['.gmdate('H:i:s')."] pass complete — {$result} answered.");

            return ExitCode::OK;
        }

        $output->line('['.gmdate('H:i:s')."] auto-respond watching questions_for_user every {$interval}s (Ctrl+C to stop).");
        while (true) {
            $result = $responder->runOnce();
            if ($result < 0) {
                $output->error('['.gmdate('H:i:s')."] channel missing/unparseable — retrying in {$interval}s.");
            } elseif ($result > 0) {
                $output->line('['.gmdate('H:i:s')."] pass complete — {$result} answered.");
            }
            sleep($interval);
        }
    }
}
