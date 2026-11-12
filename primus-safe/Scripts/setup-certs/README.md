# Enterprise CA setup

The installer uses the two public certificates bundled with SaFE.

On Linux, run from the repository:

    bash Scripts/setup-certs/setup.sh

On Windows, run Scripts/setup-certs/setup.bat from an Administrator terminal.

From the SaFE console, download the installer and both certificate files into the same directory before running it. The installer configures the system trust store, Node.js, and Python certifi when available. Restart Cursor or VS Code after installation.

Container builds can copy Web/apps/safe/public/setup-certs to the build context and run its Linux installer.
