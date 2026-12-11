#!/usr/bin/env bash
#
# Print setup instructions for a new laptop (macOS, Linux or Windows). Prints only;
# it changes nothing. Usage: bash scripts/instructions.sh
#
cat <<'TXT'
any-loop: setup on a new laptop
===============================

Pick ONE route.

A) Docker (recommended on Windows, no local PHP needed)
   Needs: Docker Desktop (Windows: WSL 2 backend) and git.
   1. In your project root:
        git clone https://github.com/mrmacsi/any-loop .tether
        echo ".tether/" >> .gitignore
   2. Create .env in the project root with:
        TELEGRAM_BOT_TOKEN=<coder bot token>
        TELEGRAM_CHAT_ID=<your chat id>
   3. Build and check:
        docker compose -f .tether/docker-compose.yml build
        docker compose -f .tether/docker-compose.yml run --rm tether system:doctor
   4. Start the listener:
        docker compose -f .tether/docker-compose.yml up -d listener
   5. Admin page (localhost only): docker compose -f .tether/docker-compose.yml up -d admin
        then open http://127.0.0.1:8787/

B) Local PHP (macOS, Linux, or Windows with Git Bash/WSL)
   Needs: PHP 8.1+ with curl and mbstring, git.
   1. Same clone and .gitignore step as A.
   2. Same .env as A.
   3. php .tether/tether system:doctor
   4. bash .tether/scripts/start.sh   (Git Bash or WSL on Windows)

Admin page from a phone on the same Wi-Fi (optional)
   Set a token first, then serve on the LAN address:
     TETHER_ADMIN_LAN=1 TETHER_ADMIN_TOKEN=<long random value> php .tether/tether admin:serve --host=0.0.0.0 --port=8788
   Open http://<laptop LAN IP>:8788/ and enter the token.

Waiting for messages without polling
   bash <path-to-any-loop>/scripts/wait.sh 540
   Blocks until the channel changes (exit 0), or exits 2 on timeout. Re-run it.

Windows notes
   - Use "php .tether\tether ..." in PowerShell, or run the bash scripts in Git Bash.
   - Keep .env and the admin token out of git and out of chat.
TXT
