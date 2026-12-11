<?php

/**
 * Command map - registering a command NEVER touches Kernel.php; add a line here.
 *
 * Each entry: '<group>:<name>' => [CommandClass::class, ...constructor args].
 */

use Tether\Commands\Admin\ServeCommand;
use Tether\Commands\Admin\SetPasswordCommand;
use Tether\Commands\Human\MessageCommand;
use Tether\Commands\Inbox\MarkReadCommand;
use Tether\Commands\Inbox\ReadCommand;
use Tether\Commands\Notify\SendCommand;
use Tether\Commands\Poll\OnceCommand;
use Tether\Commands\Poll\RunCommand;
use Tether\Commands\State\ResetCommand;
use Tether\Commands\State\WriteCommand;
use Tether\Commands\Supervisor\CommsCommand;
use Tether\Commands\System\AutoRespondCommand;
use Tether\Commands\System\DoctorCommand;
use Tether\Commands\System\ListenCommand;
use Tether\Commands\System\PreflightCommand;
use Tether\Commands\System\PurgeCommand;
use Tether\Commands\System\RelayCommand;
use Tether\Commands\System\StartCommand;
use Tether\Commands\System\StopCommand;
use Tether\Commands\Task\TaskCommand;

return [
    'human:message' => [MessageCommand::class],
    'inbox:read' => [ReadCommand::class],
    'inbox:mark-read' => [MarkReadCommand::class],
    'state:write' => [WriteCommand::class],
    'state:reset' => [ResetCommand::class],
    'task:list' => [TaskCommand::class, 'list'],
    'task:add' => [TaskCommand::class, 'add'],
    'task:start' => [TaskCommand::class, 'start'],
    'task:set' => [TaskCommand::class, 'set'],
    'task:complete' => [TaskCommand::class, 'complete'],
    'task:resolve' => [TaskCommand::class, 'resolve'],
    'notify:send' => [SendCommand::class],
    'poll:run' => [RunCommand::class],
    'poll:once' => [OnceCommand::class],
    'sup:cycle' => [CommsCommand::class, 'cycle'],
    'sup:status' => [CommsCommand::class, 'status'],
    'sup:pending' => [CommsCommand::class, 'pending'],
    'sup:answer' => [CommsCommand::class, 'answer'],
    'sup:remind' => [CommsCommand::class, 'remind'],
    'sup:rules-check' => [CommsCommand::class, 'rules-check'],
    'sup:report' => [CommsCommand::class, 'report'],
    'sup:self-remind' => [CommsCommand::class, 'self-remind'],
    'sup:coder-self-remind' => [CommsCommand::class, 'coder-self-remind'],
    'system:listen' => [ListenCommand::class],
    'system:relay' => [RelayCommand::class],
    'system:doctor' => [DoctorCommand::class],
    'system:preflight' => [PreflightCommand::class],
    'system:start' => [StartCommand::class],
    'system:stop' => [StopCommand::class],
    'system:purge' => [PurgeCommand::class],
    'admin:serve' => [ServeCommand::class],
    'admin:set-password' => [SetPasswordCommand::class],
    'system:auto-respond' => [AutoRespondCommand::class],
];
