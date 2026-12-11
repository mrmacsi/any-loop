<?php

namespace Tether\Commands\Task;

/** Domain exit reasons for task commands (wire-compatible with legacy task.php). */
final class TaskExitCode
{
    /** Start blocked: another task is already active. */
    public const BLOCKED_ACTIVE_TASK = 3;

    /** Start blocked: a communication is open (awaiting_user or unread message). */
    public const BLOCKED_OPEN_COMMUNICATION = 4;
}
