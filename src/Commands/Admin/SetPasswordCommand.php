<?php

namespace Tether\Commands\Admin;

use Tether\Console\Command;
use Tether\Console\ExitCode;
use Tether\Console\Input;
use Tether\Console\Output;

final class SetPasswordCommand extends Command
{
    public function name(): string
    {
        return 'admin:set-password';
    }

    public function description(): string
    {
        return 'Set the admin page login (needed for LAN access). Password is read from stdin.';
    }

    public function usage(): string
    {
        return 'php .tether/tether admin:set-password <username>   (then type the password, or pipe it in)';
    }

    public function handle(Input $input, Output $output): int
    {
        $user = trim((string) ($input->positionals()[0] ?? ''));
        if ($user === '') {
            $output->error('Usage: '.$this->usage());

            return ExitCode::ERROR;
        }

        // Read the password from stdin; hide the typing on an interactive Unix terminal.
        $hide = PHP_OS_FAMILY !== 'Windows' && function_exists('posix_isatty') && posix_isatty(STDIN);
        if ($hide) {
            fwrite(STDERR, 'Password: ');
            shell_exec('stty -echo');
        }
        $pass = rtrim((string) fgets(STDIN), "\r\n");
        if ($hide) {
            shell_exec('stty echo');
            fwrite(STDERR, PHP_EOL);
        }
        if (strlen($pass) < 8) {
            $output->error('Password must be at least 8 characters.');

            return ExitCode::ERROR;
        }

        $file = tether_admin_credentials_file();
        $json = json_encode(['user' => $user, 'hash' => password_hash($pass, PASSWORD_DEFAULT)]);
        if (file_put_contents($file, $json) === false) {
            $output->error('Could not write '.$file);

            return ExitCode::ERROR;
        }
        @chmod($file, 0600);
        $output->line("Admin login set for '{$user}'. It applies on the next page load.");

        return ExitCode::OK;
    }
}
