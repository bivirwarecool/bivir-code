; bivir code — installer script for Inno Setup 6.3+ (tested with 6.7.3).
; Build:  ISCC.exe installer\bivir.iss
; Output: dist\bivir-setup.exe
;
; The wizard offers every language supported by bivir code. The translations in
; languages\ are the official Inno Setup language files (6.7.3) and the
; official Inno Setup "unofficial" translations for Chinese, Hindi, Indonesian
; and Vietnamese from jrsoftware/issrc (tag is-6_7_3).

#define MyAppName "bivir code"
#define MyAppVersion "0.2.3"
#define MyAppPublisher "bivir"
#define MyAppExeName "bivir.exe"
#define MyAppId "{{8F3B6C2A-5D74-4E9B-9A61-2C7E4B1D9F30}"

[Setup]
AppId={#MyAppId}
AppName={#MyAppName}
AppVersion={#MyAppVersion}
AppVerName={#MyAppName} {#MyAppVersion}
AppPublisher={#MyAppPublisher}
VersionInfoVersion=0.2.3.0
VersionInfoProductName={#MyAppName}
VersionInfoProductVersion={#MyAppVersion}
VersionInfoDescription={#MyAppName} Setup
DefaultDirName={autopf}\bivir code
DefaultGroupName={#MyAppName}
DisableProgramGroupPage=yes
DisableWelcomePage=no
PrivilegesRequired=lowest
PrivilegesRequiredOverridesAllowed=dialog
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
OutputDir=..\dist
OutputBaseFilename=bivir-setup
SetupIconFile=..\internal\desktop\assets\icon.ico
UninstallDisplayIcon={app}\{#MyAppExeName}
UninstallDisplayName={#MyAppName}
WizardStyle=modern dynamic
WizardImageFile=assets\wizard-banner.png
WizardImageFileDynamicDark=assets\wizard-banner.png
WizardSmallImageFile=assets\wizard-small.png
WizardSmallImageFileDynamicDark=assets\wizard-small.png
Compression=lzma2/max
SolidCompression=yes
CloseApplications=yes
RestartApplications=no
SetupLogging=yes
ShowLanguageDialog=yes
AllowNoIcons=yes

[Languages]
Name: "russian"; MessagesFile: "languages\Russian.isl"
Name: "english"; MessagesFile: "compiler:Default.isl"
Name: "spanish"; MessagesFile: "languages\Spanish.isl"
Name: "chinese"; MessagesFile: "languages\ChineseSimplified.isl"
Name: "hindi"; MessagesFile: "languages\Hindi.islu"
Name: "arabic"; MessagesFile: "languages\Arabic.isl"
Name: "portuguese"; MessagesFile: "languages\BrazilianPortuguese.isl"
Name: "french"; MessagesFile: "languages\French.isl"
Name: "german"; MessagesFile: "languages\German.isl"
Name: "japanese"; MessagesFile: "languages\Japanese.isl"
Name: "korean"; MessagesFile: "languages\Korean.isl"
Name: "italian"; MessagesFile: "languages\Italian.isl"
Name: "turkish"; MessagesFile: "languages\Turkish.isl"
Name: "vietnamese"; MessagesFile: "languages\Vietnamese.isl"
Name: "indonesian"; MessagesFile: "languages\Indonesian.isl"
Name: "polish"; MessagesFile: "languages\Polish.isl"
Name: "ukrainian"; MessagesFile: "languages\Ukrainian.isl"
Name: "dutch"; MessagesFile: "languages\Dutch.isl"

[CustomMessages]
russian.WebView2Missing=Для работы bivir code нужен компонент Microsoft Edge WebView2 Runtime.%n%nВ системе его нет. Открыть официальную страницу загрузки Microsoft?%n%nУстановка продолжится, но окно приложения не откроется, пока Runtime не будет установлен.
english.WebView2Missing=bivir code needs Microsoft Edge WebView2 Runtime.%n%nIt was not found on this computer. Open the official Microsoft download page?%n%nSetup will continue, but the app window will not open until the Runtime is installed.
spanish.WebView2Missing=bivir code necesita Microsoft Edge WebView2 Runtime.%n%nNo está instalado en el sistema. ¿Abrir la página de descarga de Microsoft? La instalación continuará, pero la ventana de la aplicación no se abrirá hasta instalar el Runtime.
chinese.WebView2Missing=bivir code 需要 Microsoft Edge WebView2 Runtime。%n%n系统中未找到该组件。是否打开 Microsoft 官方下载页面？安装会继续，但在安装 Runtime 之前，应用窗口无法打开。
hindi.WebView2Missing=bivir code को Microsoft Edge WebView2 Runtime की आवश्यकता है।%n%nयह सिस्टम में नहीं मिला। क्या Microsoft का डाउनलोड पृष्ठ खोलें? इंस्टॉलेशन जारी रहेगा, लेकिन Runtime इंस्टॉल होने तक ऐप विंडो नहीं खुलेगी।
arabic.WebView2Missing=يحتاج bivir code إلى المكوّن Microsoft Edge WebView2 Runtime.%n%nلم يتم العثور عليه في النظام. هل تريد فتح صفحة التنزيل من Microsoft؟ ستستمر عملية التثبيت، لكن نافذة التطبيق لن تُفتح حتى يتم تثبيت Runtime.
portuguese.WebView2Missing=O bivir code precisa do Microsoft Edge WebView2 Runtime.%n%nEle não foi encontrado no sistema. Abrir a página de download da Microsoft? A instalação continuará, mas a janela do aplicativo não abrirá até o Runtime ser instalado.
french.WebView2Missing=bivir code nécessite Microsoft Edge WebView2 Runtime.%n%nIl est introuvable sur ce PC. Ouvrir la page de téléchargement Microsoft ? L’installation continuera, mais la fenêtre de l’application ne s’ouvrira pas tant que le Runtime ne sera pas installé.
german.WebView2Missing=bivir code benötigt Microsoft Edge WebView2 Runtime.%n%nEs wurde nicht gefunden. Die Microsoft-Downloadseite öffnen? Das Setup wird fortgesetzt, aber das App-Fenster öffnet sich erst, nachdem die Runtime installiert wurde.
japanese.WebView2Missing=bivir code には Microsoft Edge WebView2 Runtime が必要です。%n%nシステムに見つかりませんでした。Microsoft のダウンロードページを開きますか？インストールは続行されますが、Runtime をインストールするまでアプリのウィンドウは開きません。
korean.WebView2Missing=bivir code를 사용하려면 Microsoft Edge WebView2 Runtime이 필요합니다.%n%n시스템에서 찾을 수 없습니다. Microsoft 다운로드 페이지를 여시겠습니까? 설치가 계속되지만 Runtime을 설치할 때까지 앱 창은 열리지 않습니다.
italian.WebView2Missing=bivir code richiede Microsoft Edge WebView2 Runtime.%n%nNon è stato trovato nel sistema. Aprire la pagina di download di Microsoft? L'installazione continuerà, ma la finestra dell'app non si aprirà finché non verrà installato il Runtime.
turkish.WebView2Missing=bivir code için Microsoft Edge WebView2 Runtime gerekir.%n%nSistemde bulunamadı. Microsoft indirme sayfası açılsın mı? Yükleme devam edecek, ancak Runtime yüklenene kadar uygulama penceresi açılmayacaktır.
vietnamese.WebView2Missing=bivir code cần Microsoft Edge WebView2 Runtime.%n%nKhông tìm thấy thành phần này trên hệ thống. Mở trang tải xuống của Microsoft? Quá trình cài đặt sẽ tiếp tục, nhưng cửa sổ ứng dụng sẽ không mở cho đến khi Runtime được cài đặt.
indonesian.WebView2Missing=bivir code memerlukan Microsoft Edge WebView2 Runtime.%n%nKomponen ini tidak ditemukan di sistem. Buka halaman unduhan Microsoft? Instalasi akan dilanjutkan, tetapi jendela aplikasi tidak akan terbuka sampai Runtime terpasang.
polish.WebView2Missing=bivir code wymaga Microsoft Edge WebView2 Runtime.%n%nNie znaleziono go w systemie. Otworzyć stronę pobierania Microsoft? Instalacja będzie kontynuowana, ale okno aplikacji nie otworzy się, dopóki Runtime nie zostanie zainstalowany.
ukrainian.WebView2Missing=Для роботи bivir code потрібен компонент Microsoft Edge WebView2 Runtime.%n%nУ системі його немає. Відкрити сторінку завантаження Microsoft? Встановлення продовжиться, але вікно застосунку не відкриється, доки Runtime не буде встановлено.
dutch.WebView2Missing=bivir code vereist Microsoft Edge WebView2 Runtime.%n%nHet is niet gevonden op dit systeem. De downloadpagina van Microsoft openen? De installatie gaat door, maar het app-venster opent pas nadat de Runtime is geïnstalleerd.

[Tasks]
Name: "desktopicon"; Description: "{cm:CreateDesktopIcon}"

[Files]
Source: "..\bivir.exe"; DestDir: "{app}"; Flags: ignoreversion

[Icons]
Name: "{autoprograms}\bivir code"; Filename: "{app}\{#MyAppExeName}"; WorkingDir: "{userdocs}"
Name: "{autodesktop}\bivir code"; Filename: "{app}\{#MyAppExeName}"; WorkingDir: "{userdocs}"; Tasks: desktopicon

[Run]
Filename: "{app}\{#MyAppExeName}"; Description: "{cm:LaunchProgram,{#MyAppName}}"; WorkingDir: "{userdocs}"; Flags: nowait postinstall skipifsilent
Filename: "{app}\{#MyAppExeName}"; WorkingDir: "{userdocs}"; Flags: nowait; Check: RelaunchAfterUpdate

[Code]
const
  WebView2Client = '{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}';
  WebView2Url = 'https://developer.microsoft.com/microsoft-edge/webview2/';

// RelaunchAfterUpdate is enabled only for the in-app updater, which runs the
// installer silently with /RELAUNCH=1 after the running bivir.exe has exited.
function RelaunchAfterUpdate(): Boolean;
begin
  Result := ExpandConstant('{param:RELAUNCH|0}') = '1';
end;

function IsRealWebView2Version(const V: String): Boolean;
begin
  Result := (V <> '') and (V <> '0.0.0.0');
end;

function WebView2Installed(): Boolean;
var
  Roots: array[0..2] of Integer;
  Keys: array[0..1] of String;
  I, J: Integer;
  Value: String;
begin
  Result := False;
  Roots[0] := HKLM64;
  Roots[1] := HKLM32;
  Roots[2] := HKCU;
  Keys[0] := 'SOFTWARE\WOW6432Node\Microsoft\EdgeUpdate\Clients\' + WebView2Client;
  Keys[1] := 'SOFTWARE\Microsoft\EdgeUpdate\Clients\' + WebView2Client;
  for I := 0 to 2 do
    for J := 0 to 1 do
      if RegQueryStringValue(Roots[I], Keys[J], 'pv', Value) then
        if IsRealWebView2Version(Value) then
        begin
          Result := True;
          Exit;
        end;
end;

function NextButtonClick(CurPageID: Integer): Boolean;
var
  ErrorCode: Integer;
begin
  Result := True;
  if (CurPageID = wpReady) and (not WebView2Installed()) then
  begin
    if MsgBox(CustomMessage('WebView2Missing'), mbConfirmation, MB_YESNO) = IDYES then
      ShellExec('open', WebView2Url, '', '', SW_SHOWNORMAL, ewNoWait, ErrorCode);
  end;
end;
