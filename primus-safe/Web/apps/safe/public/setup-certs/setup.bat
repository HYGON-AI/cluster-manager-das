@echo off
setlocal
set "CERT_DIR=%USERPROFILE%\.primus-certs"
set "ROOT_CA=%~dp0enterprise-root-ca.crt"
set "ISSUING_CA=%~dp0enterprise-issuing-ca.crt"
if not exist "%ROOT_CA%" (
    echo ERROR: Missing %ROOT_CA%.
    exit /b 1
)
if not exist "%ISSUING_CA%" (
    echo ERROR: Missing %ISSUING_CA%.
    exit /b 1
)
if not exist "%CERT_DIR%" mkdir "%CERT_DIR%" || exit /b 1

set "ROOT_LOG=%TEMP%\primus-cert-root-%RANDOM%-%RANDOM%.log"
certutil -addstore -f Root "%ROOT_CA%" >"%ROOT_LOG%" 2>&1 || (
    echo ERROR: Root CA installation failed. Run as Administrator. Log: "%ROOT_LOG%"
    exit /b 1
)
set "ISSUING_LOG=%TEMP%\primus-cert-issuing-%RANDOM%-%RANDOM%.log"
certutil -addstore -f CA "%ISSUING_CA%" >"%ISSUING_LOG%" 2>&1 || (
    echo ERROR: Issuing CA installation failed. Run as Administrator. Log: "%ISSUING_LOG%"
    exit /b 1
)

set "CERT_CHAIN=%CERT_DIR%\enterprise-ca-chain.pem"
copy /b "%ROOT_CA%"+"%ISSUING_CA%" "%CERT_CHAIN%" >nul || exit /b 1
setx NODE_EXTRA_CA_CERTS "%CERT_CHAIN%" >nul || exit /b 1
where python >nul 2>&1
if errorlevel 1 goto :done
python -c "import certifi" >nul 2>&1
if errorlevel 1 goto :done
python -c "import certifi,os,pathlib,re; p=rb'-----BEGIN CERTIFICATE-----.*?-----END CERTIFICATE-----'; b=pathlib.Path(certifi.where()); known={b''.join(c.split()) for c in re.findall(p,b.read_bytes(),re.S)}; missing=[c for c in re.findall(p,pathlib.Path(os.environ['CERT_CHAIN']).read_bytes(),re.S) if b''.join(c.split()) not in known]; b.open('ab').write(b'\n'+b'\n'.join(missing)+b'\n') if missing else None"
if errorlevel 1 echo WARNING: The Python certifi bundle could not be updated.
:done
echo Certificate installation complete. Restart Cursor or VS Code to use the new configuration.
endlocal
