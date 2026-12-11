<?php

namespace Tether\Commands\State;

use Tether\Console\Command;
use Tether\Console\ExitCode;
use Tether\Console\Input;
use Tether\Console\Output;
use Tether\Services\Channel\ChannelStore;
use Tether\Support\DeepMerge;

/**
 * Full port of state.php: locked merge of the AGENT-OWNED channel fields only.
 * user_communications / tasks stay untouched so a message appended mid-update
 * is never lost; `agents` deep-merges; question timing is preserved by id.
 */
final class WriteCommand extends Command
{
    private const AGENT_OWNED_KEYS = ['status', 'agent_reasoning', 'questions_for_user', 'next_actions', 'dry_run', 'agents'];

    public function name(): string
    {
        return 'state:write';
    }

    public function description(): string
    {
        return 'Merge agent-owned fields into the channel under lock (JSON via stdin or --from=FILE).';
    }

    public function usage(): string
    {
        return "printf '%s' '<json>' | php .tether/tether state:write   (or --from=FILE)";
    }

    public function handle(Input $input, Output $output): int
    {
        $from = $input->flag('from');
        if ($from !== null && $from !== '') {
            if (! is_file($from)) {
                $output->error("Proposal file not found: {$from}");

                return ExitCode::ERROR;
            }
            $raw = (string) file_get_contents($from);
        } else {
            $raw = $input->stdin();
        }

        if (trim($raw) === '') {
            $output->error('No proposal JSON provided (use --from=FILE or pipe via stdin).');

            return ExitCode::ERROR;
        }

        $proposal = json_decode($raw, true);
        if (! is_array($proposal)) {
            $output->error('Proposal is not valid JSON.');

            return ExitCode::ERROR;
        }

        $applied = [];
        $ok = (new ChannelStore)->mutate(function (array $data) use ($proposal, &$applied): array {
            foreach (self::AGENT_OWNED_KEYS as $key) {
                if (! array_key_exists($key, $proposal)) {
                    continue;
                }
                if ($key === 'agents' && is_array($proposal[$key]) && isset($data[$key]) && is_array($data[$key])) {
                    $data[$key] = DeepMerge::merge($data[$key], $proposal[$key]);
                } elseif ($key === 'questions_for_user' && is_array($proposal[$key])) {
                    // Never reset the supervisor's grace clock or clobber answers.
                    $data[$key] = tether_preserve_question_timing(
                        $proposal[$key],
                        isset($data[$key]) && is_array($data[$key]) ? $data[$key] : [],
                    );
                } else {
                    $data[$key] = $proposal[$key];
                }
                $applied[] = $key;
            }

            return $data;
        });

        if (! $ok) {
            $output->error('Failed to update channel (missing/unparseable tether.json or lock failure).');

            return ExitCode::ERROR;
        }

        $output->line('Applied agent fields: '.($applied === [] ? '(none)' : implode(', ', $applied)).'. user_communications/tasks/agents preserved.');

        return ExitCode::OK;
    }
}
