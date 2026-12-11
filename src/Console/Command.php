<?php

namespace Tether\Console;

/** Base class for every tether command. */
abstract class Command
{
    /** e.g. "task:add" */
    abstract public function name(): string;

    abstract public function description(): string;

    /** One usage line shown by --help and `tether list`. */
    abstract public function usage(): string;

    abstract public function handle(Input $input, Output $output): int;
}
