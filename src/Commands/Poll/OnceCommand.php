<?php

namespace Tether\Commands\Poll;

use Tether\Console\Command;
use Tether\Console\Input;
use Tether\Console\Output;
use Tether\Services\Poll\PollService;

final class OnceCommand extends Command
{
    public function name(): string
    {
        return 'poll:once';
    }

    public function description(): string
    {
        return 'Single poll cycle + heartbeat; emits next_wait_ms for callers driving their own cadence.';
    }

    public function usage(): string
    {
        return 'php .tether/tether poll:once [--cycle=N] [--max-cycles=100] [--no-heartbeat] [--pretty]';
    }

    public function handle(Input $input, Output $output): int
    {
        $service = new PollService;
        $cycle = max(1, (int) ($input->flag('cycle') ?: 1));
        $maxCycles = max(1, (int) ($input->flag('max-cycles') ?: PollService::MAX_CYCLES));

        ['payload' => $payload, 'code' => $code] = $service->once(
            $cycle,
            $maxCycles,
            ! $input->hasFlag('no-heartbeat'),
        );

        $output->json($payload, $input->hasFlag('pretty'));

        return $code;
    }
}
