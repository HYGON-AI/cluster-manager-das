@echo off
setlocal

set "REPO_RAW=https://raw.githubusercontent.com/AMD-AGI/Primus-SaFE/main/Scripts/setup-certs"
set "CERT_DIR=%USERPROFILE%\.amd-certs"

echo [1/4] Downloading CA certificates from GitHub...
if not exist "%CERT_DIR%" mkdir "%CERT_DIR%"
curl -fsSL "%REPO_RAW%/amd-root-ca.crt"    -o "%CERT_DIR%\enterprise-root-ca.crt"
curl -fsSL "%REPO_RAW%/amd-issuing-ca.crt" -o "%CERT_DIR%\enterprise-issuing-ca.crt"

if /I "%PRIMUS_SAFE_PLATFORM%"=="amd" echo [2/4] Installing AMD Root CA to Windows trust store...
if /I not "%PRIMUS_SAFE_PLATFORM%"=="amd" echo [2/4] Installing enterprise Root CA to Windows trust store...
set "CERT_INSTALL_LOG=%TEMP%\primus-cert-root-%RANDOM%-%RANDOM%.log"
if /I "%PRIMUS_SAFE_PLATFORM%"=="amd" (
    certutil -addstore -f "Root" "%CERT_DIR%\enterprise-root-ca.crt"
) else (
    certutil -addstore -f "Root" "%CERT_DIR%\enterprise-root-ca.crt" >"%CERT_INSTALL_LOG%" 2>&1
)
if %ERRORLEVEL% neq 0 (
    echo ERROR: Failed to install Root CA. Run this script as Administrator.
    if /I not "%PRIMUS_SAFE_PLATFORM%"=="amd" echo Private tool diagnostics: %CERT_INSTALL_LOG%
    exit /b 1
)

if /I "%PRIMUS_SAFE_PLATFORM%"=="amd" echo [3/4] Installing AMD Issuing CA to Windows trust store...
if /I not "%PRIMUS_SAFE_PLATFORM%"=="amd" echo [3/4] Installing enterprise Issuing CA to Windows trust store...
set "CERT_INSTALL_LOG=%TEMP%\primus-cert-issuing-%RANDOM%-%RANDOM%.log"
if /I "%PRIMUS_SAFE_PLATFORM%"=="amd" (
    certutil -addstore -f "CA" "%CERT_DIR%\enterprise-issuing-ca.crt"
) else (
    certutil -addstore -f "CA" "%CERT_DIR%\enterprise-issuing-ca.crt" >"%CERT_INSTALL_LOG%" 2>&1
)
if %ERRORLEVEL% neq 0 (
    echo ERROR: Failed to install Issuing CA. Run this script as Administrator.
    if /I not "%PRIMUS_SAFE_PLATFORM%"=="amd" echo Private tool diagnostics: %CERT_INSTALL_LOG%
    exit /b 1
)

echo [4/6] Configuring Node.js to use the CA certificates...
copy /b "%CERT_DIR%\enterprise-root-ca.crt"+"%CERT_DIR%\enterprise-issuing-ca.crt" "%CERT_DIR%\amd-ca-chain.pem" >nul
setx NODE_EXTRA_CA_CERTS "%CERT_DIR%\amd-ca-chain.pem"

echo [5/6] Appending CA certs to Python certifi bundle...
where python >nul 2>&1
if %ERRORLEVEL% neq 0 (
    echo   Python not found, skipping.
    goto :skip_python
)
for /f "delims=" %%B in ('python -c "import certifi; print(certifi.where())" 2^>nul') do set "BUNDLE=%%B"
if not defined BUNDLE (
    echo   Python certifi not found, skipping.
    goto :skip_python
)
findstr /c:"AMD Corporate Root CA" "%BUNDLE%" >nul 2>&1
if %ERRORLEVEL% equ 0 (
    if /I "%PRIMUS_SAFE_PLATFORM%"=="amd" echo   certifi bundle already contains AMD certs, skipping.
    if /I not "%PRIMUS_SAFE_PLATFORM%"=="amd" echo   certifi bundle already contains enterprise CA certificates, skipping.
    goto :skip_python
)
type "%CERT_DIR%\enterprise-root-ca.crt" >> "%BUNDLE%"
type "%CERT_DIR%\enterprise-issuing-ca.crt" >> "%BUNDLE%"
if /I "%PRIMUS_SAFE_PLATFORM%"=="amd" echo   Appended AMD certs to %BUNDLE%
if /I not "%PRIMUS_SAFE_PLATFORM%"=="amd" echo   Appended enterprise CA certificates to %BUNDLE%
:skip_python

echo [6/6] Done!
echo.
if /I "%PRIMUS_SAFE_PLATFORM%"=="amd" echo   curl, python (requests/httpx), Node.js (Cursor) will now trust AMD internal services.
if /I not "%PRIMUS_SAFE_PLATFORM%"=="amd" echo   curl, python (requests/httpx), Node.js (Cursor) will now trust enterprise internal services.
echo   Restart Cursor to pick up the new environment variable.

endlocal
