<?php

namespace Tether\Commands\Poll;

use Tether\Console\Command;
use Tether\Console\Input;
use Tether\Console\Output;
use Tether\Services\Poll\PollService;

final class RunCommand extends Command
{
    public function name(): string
    {
        return 'poll:run';
    }

    public function description(): string
    {
        return 'Blocking tiered poll loop; returns when actionable (exit 0) / idle cap (3) / close_now (4).';
    }

    public function usage(): string
    {
        return 'php .tether/tether poll:run [--pretty] [--max-cycles=100] [--no-heartbeat]';
    }

    public function handle(Input $input, Output $output): int
    {
        $service = new PollService;
        $maxCycles = max(1, (int) ($input->flag('max-cycles') ?: PollService::MAX_CYCLES));

        ['payload' => $payload, 'code' => $code] = $service->runBlocking(
            $maxCycles,
            ! $input->hasFlag('no-heartbeat'),
        );

        $output->json($payload, $input->hasFlag('pretty'));

        return $code;
    }
}
