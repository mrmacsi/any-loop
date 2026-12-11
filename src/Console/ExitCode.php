<?php

namespace Tether\Console;

/**
 * Generic console exit codes only. Domain-specific reasons (task gates,
 * supervisor stand-down) live next to their own commands - see
 * Tether\Commands\Task\TaskExitCode and Tether\Commands\Supervisor\SupervisorExitCode -
 * and map onto the process exit status without leaking domain knowledge here.
 */
final class ExitCode
{
    public const OK = 0;

    public const ERROR = 1;

    /** Nothing to do: no unread messages, no pending questions, no change. */
    public const NOTHING = 2;
}
