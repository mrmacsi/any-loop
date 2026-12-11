<?php

namespace Tether\Commands\State;

use stdClass;
use Tether\Console\Command;
use Tether\Console\ExitCode;
use Tether\Console\Input;
use Tether\Console\Output;

/**
 * Reset the tether channel to a clean initial state (native port of the
 * retired old/reset.php). Writes through the same exclusive-lock primitive
 * (tether_mutate_locked) as every other writer, so it can never corrupt the
 * channel or race the Telegram listener. By default it wipes everything: no
 * tasks, no questions, no unread messages, status back to working, empty
 * reasoning/actions, dry_run cleared, and agents reset to empty
 * {supervisor:{}, coder:{}} objects.
 */
final class ResetCommand extends Command
{
    public function name(): string
    {
        return 'state:reset';
    }

    public function description(): string
    {
        return 'Reset the channel to a clean initial state (--keep-tasks/--keep-agents/--keep-user-comms/--dry-run).';
    }

    public function usage(): string
    {
        return 'php .tether/tether state:reset [--keep-agents] [--keep-tasks] [--keep-user-comms] [--dry-run]';
    }

    public function handle(Input $input, Output $output): int
    {
        $keepAgents = $input->hasFlag('keep-agents');
        $keepTasks = $input->hasFlag('keep-tasks');
        $keepUserComms = $input->hasFlag('keep-user-comms');

        // Fresh clean-slate channel from the current state, honouring the
        // --keep-* flags. Empty agents default to {"supervisor":{}, "coder":{}}
        // (stdClass objects, not arrays) so json_encode emits {} — exactly the
        // shape the supervisor already maintains.
        $build = static function (array $current) use ($keepAgents, $keepTasks, $keepUserComms): array {
            $fresh = [
                'status' => 'working',
                'agent_reasoning' => [],
                'questions_for_user' => [],
                'next_actions' => [],
                'dry_run' => ['required' => false, 'commands' => [], 'impact' => ''],
                'user_communications' => [],
                'tasks' => [],
                'agents' => [
                    'supervisor' => new stdClass,
                    'coder' => new stdClass,
                ],
            ];

            if ($keepAgents && isset($current['agents'])) {
                $fresh['agents'] = $current['agents'];
            }
            if ($keepTasks && isset($current['tasks'])) {
                $fresh['tasks'] = $current['tasks'];
            }
            if ($keepUserComms && isset($current['user_communications'])) {
                $fresh['user_communications'] = $current['user_communications'];
            }

            return $fresh;
        };

        if ($input->hasFlag('dry-run')) {
            $output->json($build(tether_read() ?? []));

            return ExitCode::OK;
        }

        if (! tether_mutate_locked(static fn (array $data): array => $build($data))) {
            $output->error('Failed to reset channel (missing/unparseable tether.json or lock failure).');

            return ExitCode::ERROR;
        }

        $output->line('tether.json reset to a clean slate.');

        return ExitCode::OK;
    }
}
