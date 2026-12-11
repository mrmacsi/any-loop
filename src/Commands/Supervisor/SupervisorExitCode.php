<?php

namespace Tether\Commands\Supervisor;

/** Domain exit reasons for supervisor commands (wire-compatible with legacy comms.php). */
final class SupervisorExitCode
{
    /** Stood down: human talking, grace window open, already answered, or throttled. */
    public const STOOD_DOWN = 5;
}
