@echo off
setlocal
where cl.exe >nul 2>nul
if %errorlevel% equ 0 goto :build

set "VSWHERE=%ProgramFiles(x86)%\Microsoft Visual Studio\Installer\vswhere.exe"
if exist "%VSWHERE%" (
    for /f "usebackq tokens=*" %%i in (`"%VSWHERE%" -latest -products * -requires Microsoft.VisualStudio.Component.VC.Tools.x86.x64 -property installationPath`) do (
        if exist "%%i\VC\Auxiliary\Build\vcvars32.bat" (
            call "%%i\VC\Auxiliary\Build\vcvars32.bat" >nul
            goto :build
        )
    )
)

echo [ERROR] MSVC x86 toolchain ^(vcvars32.bat^) not found. Run from x86 Native Tools Command Prompt.
exit /b 1

:build
cd /d "%~dp0"
cl /nologo /W3 /DUNICODE /D_UNICODE /std:c++17 /utf-8 /O2 /MT /EHa /LD BotPartyAI.cpp /link /OUT:BotPartyAI.dll /SUBSYSTEM:WINDOWS,5.01 user32.lib kernel32.lib
if errorlevel 1 exit /b 1
echo BUILD_OK
