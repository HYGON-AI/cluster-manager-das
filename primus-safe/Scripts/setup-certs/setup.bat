@echo off
call "%~dp0..\..\Web\apps\safe\public\setup-certs\setup.bat" %*
exit /b %ERRORLEVEL%
