package pispeaker

import (
	"encoding/json"
	"strings"
)

// statusTexts holds the :8090 status page's strings, one table per app
// language (the same set the desktop app's i18n bundles and the phone remote
// carry). English is the fallback for any unknown browser language. The page
// picks its language client-side from the browser's languages, as the phone
// remote does, and offers a picker for the rest.
var statusTexts = map[string]map[string]string{
	"en": {
		"name":        "English",
		"title":       "STR Raspberry Pi Speaker",
		"intro":       "This Raspberry Pi shows up in the ST Reborn desktop app as a speaker of its own. Open the app on a computer in the same network and pick this speaker to play internet radio or a stream URL through the Pi's audio output.",
		"nowPlaying":  "Now playing:",
		"nothing":     "Nothing",
		"unreachable": "Speaker is not reachable.",
		"note":        "Volume, mute and standby work from the app. Spotify, groups and agent updates from the app are not supported on a Raspberry Pi speaker.",
		"langAuto":    "Automatic",
		"langLabel":   "Language",
	},
	"de": {
		"name":        "Deutsch",
		"title":       "STR Raspberry Pi Lautsprecher",
		"intro":       "Dieser Raspberry Pi erscheint in der ST Reborn Desktop-App als eigener Lautsprecher. Öffne die App auf einem Computer im selben Netzwerk und wähle diesen Lautsprecher, um Internetradio oder eine Stream-URL über den Audioausgang des Pi abzuspielen.",
		"nowPlaying":  "Läuft gerade:",
		"nothing":     "Nichts",
		"unreachable": "Der Lautsprecher ist nicht erreichbar.",
		"note":        "Lautstärke, Stummschaltung und Standby funktionieren aus der App. Spotify, Gruppen und Agent-Updates aus der App werden auf einem Raspberry Pi Lautsprecher nicht unterstützt.",
		"langAuto":    "Automatisch",
		"langLabel":   "Sprache",
	},
	"fr": {
		"name":        "Français",
		"title":       "Enceinte STR Raspberry Pi",
		"intro":       "Ce Raspberry Pi apparaît dans l'application de bureau ST Reborn comme une enceinte à part entière. Ouvrez l'application sur un ordinateur du même réseau et choisissez cette enceinte pour lire la radio Internet ou une URL de flux via la sortie audio du Pi.",
		"nowPlaying":  "Lecture en cours :",
		"nothing":     "Rien",
		"unreachable": "L'enceinte n'est pas joignable.",
		"note":        "Le volume, la coupure du son et la veille fonctionnent depuis l'application. Spotify, les groupes et les mises à jour de l'agent depuis l'application ne sont pas pris en charge sur une enceinte Raspberry Pi.",
		"langAuto":    "Automatique",
		"langLabel":   "Langue",
	},
	"es": {
		"name":        "Español",
		"title":       "Altavoz STR Raspberry Pi",
		"intro":       "Esta Raspberry Pi aparece en la aplicación de escritorio de ST Reborn como un altavoz propio. Abre la aplicación en un ordenador de la misma red y elige este altavoz para reproducir radio por internet o una URL de transmisión a través de la salida de audio de la Pi.",
		"nowPlaying":  "Reproduciendo ahora:",
		"nothing":     "Nada",
		"unreachable": "No se puede contactar con el altavoz.",
		"note":        "El volumen, el silencio y la espera funcionan desde la aplicación. Spotify, los grupos y las actualizaciones del agente desde la aplicación no son compatibles con un altavoz Raspberry Pi.",
		"langAuto":    "Automático",
		"langLabel":   "Idioma",
	},
	"it": {
		"name":        "Italiano",
		"title":       "Altoparlante STR Raspberry Pi",
		"intro":       "Questo Raspberry Pi appare nell'app desktop di ST Reborn come un altoparlante a sé. Apri l'app su un computer nella stessa rete e scegli questo altoparlante per riprodurre radio internet o un URL di flusso dall'uscita audio del Pi.",
		"nowPlaying":  "In riproduzione:",
		"nothing":     "Niente",
		"unreachable": "L'altoparlante non è raggiungibile.",
		"note":        "Volume, muto e standby funzionano dall'app. Spotify, i gruppi e gli aggiornamenti dell'agente dall'app non sono supportati su un altoparlante Raspberry Pi.",
		"langAuto":    "Automatico",
		"langLabel":   "Lingua",
	},
	"nl": {
		"name":        "Nederlands",
		"title":       "STR Raspberry Pi-speaker",
		"intro":       "Deze Raspberry Pi verschijnt in de ST Reborn desktop-app als een eigen speaker. Open de app op een computer in hetzelfde netwerk en kies deze speaker om internetradio of een stream-URL af te spelen via de audio-uitgang van de Pi.",
		"nowPlaying":  "Speelt nu:",
		"nothing":     "Niets",
		"unreachable": "De speaker is niet bereikbaar.",
		"note":        "Volume, dempen en stand-by werken vanuit de app. Spotify, groepen en agent-updates vanuit de app worden niet ondersteund op een Raspberry Pi-speaker.",
		"langAuto":    "Automatisch",
		"langLabel":   "Taal",
	},
	"pt-BR": {
		"name":        "Português (Brasil)",
		"title":       "Caixa de som STR Raspberry Pi",
		"intro":       "Este Raspberry Pi aparece no aplicativo para computador do ST Reborn como uma caixa de som própria. Abra o aplicativo em um computador na mesma rede e escolha esta caixa de som para tocar rádio pela internet ou uma URL de transmissão pela saída de áudio do Pi.",
		"nowPlaying":  "Tocando agora:",
		"nothing":     "Nada",
		"unreachable": "Não é possível alcançar a caixa de som.",
		"note":        "Volume, mudo e espera funcionam pelo aplicativo. Spotify, grupos e atualizações do agente pelo aplicativo não são compatíveis com uma caixa de som Raspberry Pi.",
		"langAuto":    "Automático",
		"langLabel":   "Idioma",
	},
	"pl": {
		"name":        "Polski",
		"title":       "Głośnik STR Raspberry Pi",
		"intro":       "Ten Raspberry Pi pojawia się w aplikacji desktopowej ST Reborn jako osobny głośnik. Otwórz aplikację na komputerze w tej samej sieci i wybierz ten głośnik, aby odtwarzać internetowe radio lub adres strumienia przez wyjście audio Pi.",
		"nowPlaying":  "Teraz odtwarzane:",
		"nothing":     "Nic",
		"unreachable": "Nie można połączyć się z głośnikiem.",
		"note":        "Głośność, wyciszenie i tryb czuwania działają z aplikacji. Spotify, grupy i aktualizacje agenta z aplikacji nie są obsługiwane na głośniku Raspberry Pi.",
		"langAuto":    "Automatycznie",
		"langLabel":   "Język",
	},
	"cs": {
		"name":        "Čeština",
		"title":       "Reproduktor STR Raspberry Pi",
		"intro":       "Toto Raspberry Pi se v počítačové aplikaci ST Reborn zobrazuje jako samostatný reproduktor. Otevřete aplikaci na počítači ve stejné síti, vyberte tento reproduktor a přes zvukový výstup Raspberry Pi můžete přehrávat internetové rádio nebo adresu streamu.",
		"nowPlaying":  "Právě hraje:",
		"nothing":     "Nic",
		"unreachable": "Reproduktor není dostupný.",
		"note":        "Hlasitost, ztlumení a pohotovostní režim fungují z aplikace. Spotify, skupiny ani aktualizace agenta z aplikace reproduktor Raspberry Pi nepodporuje.",
		"langAuto":    "Automaticky",
		"langLabel":   "Jazyk",
	},
	"sv": {
		"name":        "Svenska",
		"title":       "STR Raspberry Pi-högtalare",
		"intro":       "Den här Raspberry Pi visas i ST Reborns skrivbordsapp som en egen högtalare. Öppna appen på en dator i samma nätverk och välj den här högtalaren för att spela internetradio eller en stream-URL via Pi:ns ljudutgång.",
		"nowPlaying":  "Spelar nu:",
		"nothing":     "Inget",
		"unreachable": "Högtalaren går inte att nå.",
		"note":        "Volym, tyst och standby fungerar från appen. Spotify, grupper och agentuppdateringar från appen stöds inte på en Raspberry Pi-högtalare.",
		"langAuto":    "Automatiskt",
		"langLabel":   "Språk",
	},
	"da": {
		"name":        "Dansk",
		"title":       "STR Raspberry Pi-højttaler",
		"intro":       "Denne Raspberry Pi vises i ST Reborns skrivebordsapp som sin egen højttaler. Åbn appen på en computer på samme netværk, og vælg denne højttaler for at afspille internetradio eller en stream-URL gennem Pi'ens lydudgang.",
		"nowPlaying":  "Spiller nu:",
		"nothing":     "Intet",
		"unreachable": "Højttaleren kan ikke nås.",
		"note":        "Lydstyrke, lyd fra og standby virker fra appen. Spotify, grupper og agentopdateringer fra appen understøttes ikke på en Raspberry Pi-højttaler.",
		"langAuto":    "Automatisk",
		"langLabel":   "Sprog",
	},
	"nb": {
		"name":        "Norsk bokmål",
		"title":       "STR Raspberry Pi-høyttaler",
		"intro":       "Denne Raspberry Pi vises i ST Reborns skrivebordsapp som en egen høyttaler. Åpne appen på en datamaskin i samme nettverk og velg denne høyttaleren for å spille internettradio eller en strøm-URL via Pi-ens lydutgang.",
		"nowPlaying":  "Spiller nå:",
		"nothing":     "Ingenting",
		"unreachable": "Høyttaleren er ikke tilgjengelig.",
		"note":        "Volum, demp og hvilemodus fungerer fra appen. Spotify, grupper og agentoppdateringer fra appen støttes ikke på en Raspberry Pi-høyttaler.",
		"langAuto":    "Automatisk",
		"langLabel":   "Språk",
	},
	"fi": {
		"name":        "Suomi",
		"title":       "STR Raspberry Pi -kaiutin",
		"intro":       "Tämä Raspberry Pi näkyy ST Rebornin työpöytäsovelluksessa omana kaiuttimenaan. Avaa sovellus samassa verkossa olevalla tietokoneella ja valitse tämä kaiutin soittaaksesi nettiradiota tai suoratoisto-URL:ää Pi:n äänilähdön kautta.",
		"nowPlaying":  "Soi nyt:",
		"nothing":     "Ei mitään",
		"unreachable": "Kaiuttimeen ei saada yhteyttä.",
		"note":        "Äänenvoimakkuus, mykistys ja valmiustila toimivat sovelluksesta. Spotify, ryhmät ja agentin päivitykset sovelluksesta eivät ole tuettuja Raspberry Pi -kaiuttimessa.",
		"langAuto":    "Automaattinen",
		"langLabel":   "Kieli",
	},
	"tr": {
		"name":        "Türkçe",
		"title":       "STR Raspberry Pi Hoparlörü",
		"intro":       "Bu Raspberry Pi, ST Reborn masaüstü uygulamasında ayrı bir hoparlör olarak görünür. Uygulamayı aynı ağdaki bir bilgisayarda açın ve internet radyosu veya bir yayın adresini Pi'nin ses çıkışından oynatmak için bu hoparlörü seçin.",
		"nowPlaying":  "Şimdi çalıyor:",
		"nothing":     "Hiçbir şey",
		"unreachable": "Hoparlöre ulaşılamıyor.",
		"note":        "Ses, sessize alma ve bekleme uygulamadan çalışır. Spotify, gruplar ve uygulamadan ajan güncellemeleri bir Raspberry Pi hoparlörde desteklenmez.",
		"langAuto":    "Otomatik",
		"langLabel":   "Dil",
	},
	"uk": {
		"name":        "Українська",
		"title":       "Колонка STR Raspberry Pi",
		"intro":       "Цей Raspberry Pi з'являється в настільному застосунку ST Reborn як окрема колонка. Відкрийте застосунок на комп'ютері в тій самій мережі та виберіть цю колонку, щоб слухати інтернет-радіо або потокову URL-адресу через аудіовихід Pi.",
		"nowPlaying":  "Зараз грає:",
		"nothing":     "Нічого",
		"unreachable": "Колонка недоступна.",
		"note":        "Гучність, вимкнення звуку та режим очікування працюють із застосунку. Spotify, групи та оновлення агента із застосунку не підтримуються на колонці Raspberry Pi.",
		"langAuto":    "Автоматично",
		"langLabel":   "Мова",
	},
	"lt": {
		"name":        "Lietuvių",
		"title":       "STR Raspberry Pi garsiakalbis",
		"intro":       "Šis Raspberry Pi ST Reborn kompiuterio programoje rodomas kaip atskiras garsiakalbis. Atidarykite programą tame pačiame tinkle esančiame kompiuteryje ir pasirinkite šį garsiakalbį, kad interneto radiją ar srauto URL grotumėte per Pi garso išvestį.",
		"nowPlaying":  "Dabar groja:",
		"nothing":     "Nieko",
		"unreachable": "Garsiakalbis nepasiekiamas.",
		"note":        "Garsumas, nutildymas ir budėjimo režimas veikia iš programos. Spotify, grupės ir agento atnaujinimai iš programos nepalaikomi Raspberry Pi garsiakalbyje.",
		"langAuto":    "Automatiškai",
		"langLabel":   "Kalba",
	},
	"lv": {
		"name":        "Latviešu",
		"title":       "STR Raspberry Pi skaļrunis",
		"intro":       "Šis Raspberry Pi ST Reborn darbvirsmas lietotnē parādās kā atsevišķs skaļrunis. Atveriet lietotni datorā tajā pašā tīklā un izvēlieties šo skaļruni, lai atskaņotu interneta radio vai straumes URL caur Pi audio izeju.",
		"nowPlaying":  "Tagad atskaņo:",
		"nothing":     "Nekas",
		"unreachable": "Skaļrunis nav sasniedzams.",
		"note":        "Skaļums, izslēgšana un gaidstāve darbojas no lietotnes. Spotify, grupas un aģenta atjauninājumi no lietotnes netiek atbalstīti Raspberry Pi skaļrunī.",
		"langAuto":    "Automātiski",
		"langLabel":   "Valoda",
	},
	"ja": {
		"name":        "日本語",
		"title":       "STR Raspberry Pi スピーカー",
		"intro":       "この Raspberry Pi は、ST Reborn デスクトップアプリに独自のスピーカーとして表示されます。同じネットワーク上のコンピューターでアプリを開き、このスピーカーを選ぶと、Pi の音声出力からインターネットラジオやストリーム URL を再生できます。",
		"nowPlaying":  "再生中:",
		"nothing":     "なし",
		"unreachable": "スピーカーに接続できません。",
		"note":        "音量、ミュート、スタンバイはアプリから操作できます。Spotify、グループ、アプリからのエージェント更新は Raspberry Pi スピーカーでは使用できません。",
		"langAuto":    "自動",
		"langLabel":   "言語",
	},
	"zh-Hans": {
		"name":        "简体中文",
		"title":       "STR Raspberry Pi 音箱",
		"intro":       "这台 Raspberry Pi 会在 ST Reborn 桌面应用中显示为一台独立的音箱。在同一网络中的电脑上打开应用并选择这台音箱，即可通过 Pi 的音频输出播放网络电台或流媒体 URL。",
		"nowPlaying":  "正在播放：",
		"nothing":     "无",
		"unreachable": "无法连接音箱。",
		"note":        "音量、静音和待机可在应用中操作。Raspberry Pi 音箱不支持从应用使用 Spotify、分组或更新代理程序。",
		"langAuto":    "自动",
		"langLabel":   "语言",
	},
	"zh-Hant": {
		"name":        "繁體中文",
		"title":       "STR Raspberry Pi 喇叭",
		"intro":       "這台 Raspberry Pi 會在 ST Reborn 桌面應用程式中顯示為獨立的喇叭。請在同一網路中的電腦上開啟應用程式並選擇這台喇叭，即可透過 Pi 的音訊輸出播放網路電台或串流 URL。",
		"nowPlaying":  "正在播放：",
		"nothing":     "無",
		"unreachable": "無法連線到喇叭。",
		"note":        "音量、靜音與待機可從應用程式操作。Raspberry Pi 喇叭不支援從應用程式使用 Spotify、群組或更新代理程式。",
		"langAuto":    "自動",
		"langLabel":   "語言",
	},
	"ar": {
		"name":        "العربية",
		"title":       "مكبر صوت STR Raspberry Pi",
		"intro":       "يظهر هذا الراسبيري باي في تطبيق ST Reborn لسطح المكتب كمكبر صوت مستقل. افتح التطبيق على حاسوب في الشبكة نفسها واختر مكبر الصوت هذا لتشغيل راديو الإنترنت أو عنوان بث عبر مخرج الصوت في Pi.",
		"nowPlaying":  "يعمل الآن:",
		"nothing":     "لا شيء",
		"unreachable": "لا يمكن الوصول إلى مكبر الصوت.",
		"note":        "يعمل مستوى الصوت وكتم الصوت والاستعداد من التطبيق. لا يدعم مكبر صوت Raspberry Pi استخدام Spotify أو المجموعات أو تحديثات الوكيل من التطبيق.",
		"langAuto":    "تلقائي",
		"langLabel":   "اللغة",
	},
}

// statusPageHTML is the small status page the emulated Bose box API (:8090)
// serves at its root. statusPage fills in the language tables; the script
// picks the browser's language (like the phone remote) and sets the text,
// direction and document language.
const statusPageHTML = `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>STR Raspberry Pi Speaker</title>
<style>body{font-family:system-ui,sans-serif;max-width:36rem;margin:2rem auto;padding:0 1rem;line-height:1.5}code{background:#eee;padding:.1rem .3rem;border-radius:3px}.lang{margin-top:1.5rem;font-size:.9rem}</style>
</head><body>
<h1 id="tpTitle">STR Raspberry Pi Speaker</h1>
<p id="tpIntro">This Raspberry Pi shows up in the ST Reborn desktop app as a speaker of its own. Open the app on a computer in the same network and pick this speaker to play internet radio or a stream URL through the Pi's audio output.</p>
<p><span id="tpNowLabel">Now playing:</span> <strong id="now">-</strong> <span id="state"></span></p>
<p id="err"></p>
<p id="tpNote">Volume, mute and standby work from the app. Spotify, groups and agent updates from the app are not supported on a Raspberry Pi speaker.</p>
<p class="lang"><label for="langPick" id="tpLangLabel">Language</label> <select id="langPick"></select></p>
<script>
var I18N = /*__STATUS_I18N__*/null;
var T = I18N.en;
function pickLang(){
  var want = [];
  try { var saved = localStorage.getItem('str.pi.lang'); if (saved && I18N[saved]) want.push(saved); } catch (e) {}
  try { want = want.concat((navigator.languages && navigator.languages.length) ? navigator.languages : [navigator.language || 'en']); } catch (e) {}
  for (var i = 0; i < want.length; i++) {
    var raw = String(want[i] || '').toLowerCase().replace(/_/g, '-');
    if (!raw) continue;
    var parts = raw.split('-');
    if (parts[0] === 'zh') {
      if (parts.indexOf('hant') >= 0) return 'zh-Hant';
      if (parts.indexOf('hans') >= 0) return 'zh-Hans';
      if (parts.indexOf('tw') >= 0 || parts.indexOf('hk') >= 0 || parts.indexOf('mo') >= 0) return 'zh-Hant';
      return 'zh-Hans';
    }
    if (parts[0] === 'pt') return 'pt-BR';
    if (parts[0] === 'no' || parts[0] === 'nn' || parts[0] === 'nb') return 'nb';
    if (I18N[parts[0]]) return parts[0];
  }
  return 'en';
}
function applyLang(){
  var code = pickLang();
  T = I18N[code] || I18N.en;
  document.documentElement.lang = code;
  document.documentElement.dir = code === 'ar' ? 'rtl' : 'ltr';
  document.title = T.title;
  document.getElementById('tpTitle').textContent = T.title;
  document.getElementById('tpIntro').textContent = T.intro;
  document.getElementById('tpNowLabel').textContent = T.nowPlaying;
  document.getElementById('tpNote').textContent = T.note;
  document.getElementById('tpLangLabel').textContent = T.langLabel;
  var el = document.getElementById('langPick');
  if (el && el.options.length) el.options[0].textContent = T.langAuto;
}
var langPick = document.getElementById('langPick');
if (langPick) {
  var auto = document.createElement('option');
  auto.value = '';
  langPick.appendChild(auto);
  var codes = Object.keys(I18N).sort(function(a, b){ return I18N[a].name.localeCompare(I18N[b].name); });
  for (var i = 0; i < codes.length; i++) {
    var opt = document.createElement('option');
    opt.value = codes[i];
    opt.textContent = I18N[codes[i]].name;
    langPick.appendChild(opt);
  }
  var saved = '';
  try { saved = localStorage.getItem('str.pi.lang') || ''; } catch (e) {}
  langPick.value = (saved && I18N[saved]) ? saved : '';
  langPick.onchange = function(){
    try { if (langPick.value) localStorage.setItem('str.pi.lang', langPick.value); else localStorage.removeItem('str.pi.lang'); } catch (e) {}
    applyLang();
  };
}
applyLang();
async function tick(){
 try{
  const r=await fetch('/api/nowplaying'); const j=await r.json();
  document.getElementById('now').textContent=j.title||j.itemName||T.nothing;
  document.getElementById('state').textContent=[j.source||'',j.playStatus||''].join(' ').trim();
  document.getElementById('err').textContent='';
 }catch(e){document.getElementById('err').textContent=T.unreachable;}
}
tick(); setInterval(tick,3000);
</script>
</body></html>`

// statusPage is the status page with the language tables embedded as JSON,
// built once at start: the tables never change at runtime.
var statusPage = func() string {
	b, _ := json.Marshal(statusTexts)
	return strings.Replace(statusPageHTML, "/*__STATUS_I18N__*/null", string(b), 1)
}()
