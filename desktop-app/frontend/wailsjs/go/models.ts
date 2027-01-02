export namespace bosefw {
	
	export class File {
	    name: string;
	    url: string;
	    generation: string;
	    deviceId: string;
	    length: number;
	    crc: number;
	
	    static createFrom(source: any = {}) {
	        return new File(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.url = source["url"];
	        this.generation = source["generation"];
	        this.deviceId = source["deviceId"];
	        this.length = source["length"];
	        this.crc = source["crc"];
	    }
	}
	export class Step {
	    id: string;
	    version: string;
	    family: string;
	    source: string;
	    url: string;
	    fileName: string;
	    zipSize: number;
	    zipSha1: string;
	    innerSize: number;
	    innerCrc32: number;
	    innerSha1: string;
	    confidence: string;
	    liveVerified: boolean;
	    networkVerified: boolean;
	    networkOk: boolean;
	    fallback: boolean;
	
	    static createFrom(source: any = {}) {
	        return new Step(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.version = source["version"];
	        this.family = source["family"];
	        this.source = source["source"];
	        this.url = source["url"];
	        this.fileName = source["fileName"];
	        this.zipSize = source["zipSize"];
	        this.zipSha1 = source["zipSha1"];
	        this.innerSize = source["innerSize"];
	        this.innerCrc32 = source["innerCrc32"];
	        this.innerSha1 = source["innerSha1"];
	        this.confidence = source["confidence"];
	        this.liveVerified = source["liveVerified"];
	        this.networkVerified = source["networkVerified"];
	        this.networkOk = source["networkOk"];
	        this.fallback = source["fallback"];
	    }
	}
	export class LadderPlan {
	    status: string;
	    family: string;
	    model: string;
	    moduleType: string;
	    current: string;
	    deviceId: string;
	    versionFrom: string;
	    steps: Step[];
	    oldStart: boolean;
	    reason?: string;
	    folder: string;
	    avoid: string[];
	    fallbacks: Record<string, Array<Step>>;
	
	    static createFrom(source: any = {}) {
	        return new LadderPlan(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.status = source["status"];
	        this.family = source["family"];
	        this.model = source["model"];
	        this.moduleType = source["moduleType"];
	        this.current = source["current"];
	        this.deviceId = source["deviceId"];
	        this.versionFrom = source["versionFrom"];
	        this.steps = this.convertValues(source["steps"], Step);
	        this.oldStart = source["oldStart"];
	        this.reason = source["reason"];
	        this.folder = source["folder"];
	        this.avoid = source["avoid"];
	        this.fallbacks = this.convertValues(source["fallbacks"], Array<Step>, true);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}

}

export namespace main {
	
	export class AppInfo {
	    version: string;
	    build: string;
	    author: string;
	    githubUrl: string;
	    websiteUrl: string;
	    donateSlogan: string;
	    updateManifestUrl: string;
	    agentSha256: string;
	    installedViaWinget: boolean;
	    linuxPackage: string;
	
	    static createFrom(source: any = {}) {
	        return new AppInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.version = source["version"];
	        this.build = source["build"];
	        this.author = source["author"];
	        this.githubUrl = source["githubUrl"];
	        this.websiteUrl = source["websiteUrl"];
	        this.donateSlogan = source["donateSlogan"];
	        this.updateManifestUrl = source["updateManifestUrl"];
	        this.agentSha256 = source["agentSha256"];
	        this.installedViaWinget = source["installedViaWinget"];
	        this.linuxPackage = source["linuxPackage"];
	    }
	}
	export class BoseBackupInfo {
	    found: boolean;
	    savedAt: string;
	    incomplete?: boolean;
	
	    static createFrom(source: any = {}) {
	        return new BoseBackupInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.found = source["found"];
	        this.savedAt = source["savedAt"];
	        this.incomplete = source["incomplete"];
	    }
	}
	export class BoxInfo {
	    name: string;
	    host: string;
	    port: number;
	    deviceID: string;
	    boxDeviceID?: string;
	    friendlyName: string;
	    model: string;
	    version: string;
	    build: string;
	    agentBinarySha256?: string;
	    agentRunningSha256?: string;
	    presetRows?: string;
	    piSpeaker?: boolean;
	    offline?: boolean;
	    offlineSinceSec?: number;
	    unreachable?: boolean;
	    strNotRunning?: boolean;
	    strSilent?: boolean;
	    otaPending?: boolean;
	    boxHealth?: string;
	    internet?: string;
	    internetReason?: string;
	    arcadeAt?: string;
	    conflictingMod?: string;
	    foreignCloudURL?: string;
	    rivalCloudURL?: string;
	    firmwareTooOld?: boolean;
	    groupKeyError?: string;
	    groupKeyErrorKind?: string;
	    weakWifiDropout?: string;
	    weakWifiDropoutAgeSec?: number;
	    speakerFaults?: string;
	    holdRefusedSource?: string;
	    holdRefusedSlot?: string;
	    holdRefusedOnKey?: string;
	    staleFolderKeySlot?: string;
	    speakerNameUnsafe?: boolean;
	    storm1036?: boolean;
	    storm1036SinceSec?: number;
	    recallRefusal?: boolean;
	    recallRefusalSinceSec?: number;
	    wlanCredsMissing?: boolean;
	    lanAddrs?: string;
	    wiredAddrs?: string;
	    wifiSignal?: string;
	    wifiLink?: string;
	    agentWifiSignal?: string;
	    serialNumber: string;
	    kind: string;
	    portVerified: boolean;
	
	    static createFrom(source: any = {}) {
	        return new BoxInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.host = source["host"];
	        this.port = source["port"];
	        this.deviceID = source["deviceID"];
	        this.boxDeviceID = source["boxDeviceID"];
	        this.friendlyName = source["friendlyName"];
	        this.model = source["model"];
	        this.version = source["version"];
	        this.build = source["build"];
	        this.agentBinarySha256 = source["agentBinarySha256"];
	        this.agentRunningSha256 = source["agentRunningSha256"];
	        this.presetRows = source["presetRows"];
	        this.piSpeaker = source["piSpeaker"];
	        this.offline = source["offline"];
	        this.offlineSinceSec = source["offlineSinceSec"];
	        this.unreachable = source["unreachable"];
	        this.strNotRunning = source["strNotRunning"];
	        this.strSilent = source["strSilent"];
	        this.otaPending = source["otaPending"];
	        this.boxHealth = source["boxHealth"];
	        this.internet = source["internet"];
	        this.internetReason = source["internetReason"];
	        this.arcadeAt = source["arcadeAt"];
	        this.conflictingMod = source["conflictingMod"];
	        this.foreignCloudURL = source["foreignCloudURL"];
	        this.rivalCloudURL = source["rivalCloudURL"];
	        this.firmwareTooOld = source["firmwareTooOld"];
	        this.groupKeyError = source["groupKeyError"];
	        this.groupKeyErrorKind = source["groupKeyErrorKind"];
	        this.weakWifiDropout = source["weakWifiDropout"];
	        this.weakWifiDropoutAgeSec = source["weakWifiDropoutAgeSec"];
	        this.speakerFaults = source["speakerFaults"];
	        this.holdRefusedSource = source["holdRefusedSource"];
	        this.holdRefusedSlot = source["holdRefusedSlot"];
	        this.holdRefusedOnKey = source["holdRefusedOnKey"];
	        this.staleFolderKeySlot = source["staleFolderKeySlot"];
	        this.speakerNameUnsafe = source["speakerNameUnsafe"];
	        this.storm1036 = source["storm1036"];
	        this.storm1036SinceSec = source["storm1036SinceSec"];
	        this.recallRefusal = source["recallRefusal"];
	        this.recallRefusalSinceSec = source["recallRefusalSinceSec"];
	        this.wlanCredsMissing = source["wlanCredsMissing"];
	        this.lanAddrs = source["lanAddrs"];
	        this.wiredAddrs = source["wiredAddrs"];
	        this.wifiSignal = source["wifiSignal"];
	        this.wifiLink = source["wifiLink"];
	        this.agentWifiSignal = source["agentWifiSignal"];
	        this.serialNumber = source["serialNumber"];
	        this.kind = source["kind"];
	        this.portVerified = source["portVerified"];
	    }
	}
	export class BoxMediaServer {
	    id: string;
	    ip: string;
	    manufacturer: string;
	    modelName: string;
	    friendlyName: string;
	    registered: boolean;
	    enabled: boolean;
	    status: string;
	
	    static createFrom(source: any = {}) {
	        return new BoxMediaServer(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.ip = source["ip"];
	        this.manufacturer = source["manufacturer"];
	        this.modelName = source["modelName"];
	        this.friendlyName = source["friendlyName"];
	        this.registered = source["registered"];
	        this.enabled = source["enabled"];
	        this.status = source["status"];
	    }
	}
	export class BoxPresetInfo {
	    slot: number;
	    source: string;
	    type: string;
	    location: string;
	    sourceAccount: string;
	    name: string;
	    strOrigin: boolean;
	    lost: boolean;
	    row2Key: boolean;
	
	    static createFrom(source: any = {}) {
	        return new BoxPresetInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.slot = source["slot"];
	        this.source = source["source"];
	        this.type = source["type"];
	        this.location = source["location"];
	        this.sourceAccount = source["sourceAccount"];
	        this.name = source["name"];
	        this.strOrigin = source["strOrigin"];
	        this.lost = source["lost"];
	        this.row2Key = source["row2Key"];
	    }
	}
	export class BoxSSHState {
	    running: boolean;
	    persistent: boolean;
	    boseMarker: boolean;
	    supported: boolean;
	
	    static createFrom(source: any = {}) {
	        return new BoxSSHState(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.running = source["running"];
	        this.persistent = source["persistent"];
	        this.boseMarker = source["boseMarker"];
	        this.supported = source["supported"];
	    }
	}
	export class CloudRestoreResult {
	    host: string;
	    name: string;
	    rebooted: boolean;
	    unplugNeeded?: boolean;
	    battery?: boolean;
	    cameBack: boolean;
	    restored: boolean;
	    stillForeign?: string;
	    error?: string;
	
	    static createFrom(source: any = {}) {
	        return new CloudRestoreResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.host = source["host"];
	        this.name = source["name"];
	        this.rebooted = source["rebooted"];
	        this.unplugNeeded = source["unplugNeeded"];
	        this.battery = source["battery"];
	        this.cameBack = source["cameBack"];
	        this.restored = source["restored"];
	        this.stillForeign = source["stillForeign"];
	        this.error = source["error"];
	    }
	}
	export class CloudRestoreTarget {
	    host: string;
	    port: number;
	    name: string;
	
	    static createFrom(source: any = {}) {
	        return new CloudRestoreTarget(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.host = source["host"];
	        this.port = source["port"];
	        this.name = source["name"];
	    }
	}
	export class CrashInfo {
	    crashed: boolean;
	    id: string;
	    when: string;
	    system: string;
	
	    static createFrom(source: any = {}) {
	        return new CrashInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.crashed = source["crashed"];
	        this.id = source["id"];
	        this.when = source["when"];
	        this.system = source["system"];
	    }
	}
	export class FirewallCheck {
	    supported: boolean;
	    checked: boolean;
	    blocked: boolean;
	    blockRules?: string[];
	    publicNetwork: boolean;
	    error?: string;
	
	    static createFrom(source: any = {}) {
	        return new FirewallCheck(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.supported = source["supported"];
	        this.checked = source["checked"];
	        this.blocked = source["blocked"];
	        this.blockRules = source["blockRules"];
	        this.publicNetwork = source["publicNetwork"];
	        this.error = source["error"];
	    }
	}
	export class FirewallUnblockResult {
	    ok: boolean;
	    declined: boolean;
	    error?: string;
	    status: FirewallCheck;
	
	    static createFrom(source: any = {}) {
	        return new FirewallUnblockResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.ok = source["ok"];
	        this.declined = source["declined"];
	        this.error = source["error"];
	        this.status = this.convertValues(source["status"], FirewallCheck);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class FirmwareFlashResult {
	    before: string;
	    after: string;
	    via: string;
	
	    static createFrom(source: any = {}) {
	        return new FirmwareFlashResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.before = source["before"];
	        this.after = source["after"];
	        this.via = source["via"];
	    }
	}
	export class FirmwareGuide {
	    model: string;
	    current: string;
	    required: string;
	    files: bosefw.File[];
	    live: boolean;
	
	    static createFrom(source: any = {}) {
	        return new FirmwareGuide(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.model = source["model"];
	        this.current = source["current"];
	        this.required = source["required"];
	        this.files = this.convertValues(source["files"], bosefw.File);
	        this.live = source["live"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class FirmwareInfo {
	    reachable: boolean;
	    model: string;
	    firmware: string;
	    short: string;
	    moduleType: string;
	    variant: string;
	    latest: string;
	    outdated: boolean;
	    deviceId: string;
	
	    static createFrom(source: any = {}) {
	        return new FirmwareInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.reachable = source["reachable"];
	        this.model = source["model"];
	        this.firmware = source["firmware"];
	        this.short = source["short"];
	        this.moduleType = source["moduleType"];
	        this.variant = source["variant"];
	        this.latest = source["latest"];
	        this.outdated = source["outdated"];
	        this.deviceId = source["deviceId"];
	    }
	}
	export class FirmwareRecheck {
	    found: boolean;
	    version: string;
	    via: string;
	    model: string;
	    moduleType: string;
	    deviceId: string;
	
	    static createFrom(source: any = {}) {
	        return new FirmwareRecheck(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.found = source["found"];
	        this.version = source["version"];
	        this.via = source["via"];
	        this.model = source["model"];
	        this.moduleType = source["moduleType"];
	        this.deviceId = source["deviceId"];
	    }
	}
	export class FirmwareStickResult {
	    ok: boolean;
	    code?: string;
	    detail?: string;
	    ejected: boolean;
	
	    static createFrom(source: any = {}) {
	        return new FirmwareStickResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.ok = source["ok"];
	        this.code = source["code"];
	        this.detail = source["detail"];
	        this.ejected = source["ejected"];
	    }
	}
	export class UpdateOutcome {
	    host: string;
	    name: string;
	    engineOnly: boolean;
	    outcome: string;
	    version: Record<string, string>;
	    confirmed: boolean;
	    verdict: string;
	    engineDelivered: boolean;
	    engineTooFull: boolean;
	    quiet: boolean;
	    unmet: string;
	    attempts: number;
	    err: string;
	    unplugFirst: boolean;
	
	    static createFrom(source: any = {}) {
	        return new UpdateOutcome(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.host = source["host"];
	        this.name = source["name"];
	        this.engineOnly = source["engineOnly"];
	        this.outcome = source["outcome"];
	        this.version = source["version"];
	        this.confirmed = source["confirmed"];
	        this.verdict = source["verdict"];
	        this.engineDelivered = source["engineDelivered"];
	        this.engineTooFull = source["engineTooFull"];
	        this.quiet = source["quiet"];
	        this.unmet = source["unmet"];
	        this.attempts = source["attempts"];
	        this.err = source["err"];
	        this.unplugFirst = source["unplugFirst"];
	    }
	}
	export class FleetOutcome {
	    rows: UpdateOutcome[];
	
	    static createFrom(source: any = {}) {
	        return new FleetOutcome(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.rows = this.convertValues(source["rows"], UpdateOutcome);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class FleetTarget {
	    host: string;
	    port: number;
	    deviceID: string;
	    name: string;
	    engineOnly: boolean;
	
	    static createFrom(source: any = {}) {
	        return new FleetTarget(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.host = source["host"];
	        this.port = source["port"];
	        this.deviceID = source["deviceID"];
	        this.name = source["name"];
	        this.engineOnly = source["engineOnly"];
	    }
	}
	export class InstallHold {
	    host: string;
	    sinceSec: number;
	    remainingSec: number;
	
	    static createFrom(source: any = {}) {
	        return new InstallHold(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.host = source["host"];
	        this.sinceSec = source["sinceSec"];
	        this.remainingSec = source["remainingSec"];
	    }
	}
	export class InstallResult {
	    step: string;
	    code: string;
	    ok: boolean;
	    message: string;
	    log: string;
	    firmware: string;
	    model: string;
	    moduleType: string;
	    variant: string;
	
	    static createFrom(source: any = {}) {
	        return new InstallResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.step = source["step"];
	        this.code = source["code"];
	        this.ok = source["ok"];
	        this.message = source["message"];
	        this.log = source["log"];
	        this.firmware = source["firmware"];
	        this.model = source["model"];
	        this.moduleType = source["moduleType"];
	        this.variant = source["variant"];
	    }
	}
	export class InstallSpeakerOutcome {
	    host: string;
	    name: string;
	    result: InstallResult;
	    installed: boolean;
	    waiting: boolean;
	    version?: Record<string, string>;
	    engineMissing: boolean;
	    engineReason?: string;
	    reason?: string;
	
	    static createFrom(source: any = {}) {
	        return new InstallSpeakerOutcome(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.host = source["host"];
	        this.name = source["name"];
	        this.result = this.convertValues(source["result"], InstallResult);
	        this.installed = source["installed"];
	        this.waiting = source["waiting"];
	        this.version = source["version"];
	        this.engineMissing = source["engineMissing"];
	        this.engineReason = source["engineReason"];
	        this.reason = source["reason"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class KeyCopyStep {
	    slot: number;
	    name: string;
	    action: string;
	    replaces?: string;
	    onSlot?: number;
	
	    static createFrom(source: any = {}) {
	        return new KeyCopyStep(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.slot = source["slot"];
	        this.name = source["name"];
	        this.action = source["action"];
	        this.replaces = source["replaces"];
	        this.onSlot = source["onSlot"];
	    }
	}
	export class KeyCopyPreview {
	    steps: KeyCopyStep[];
	
	    static createFrom(source: any = {}) {
	        return new KeyCopyPreview(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.steps = this.convertValues(source["steps"], KeyCopyStep);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class KeyCopySkip {
	    slot: number;
	    name: string;
	    onSlot?: number;
	    reason?: string;
	
	    static createFrom(source: any = {}) {
	        return new KeyCopySkip(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.slot = source["slot"];
	        this.name = source["name"];
	        this.onSlot = source["onSlot"];
	        this.reason = source["reason"];
	    }
	}
	export class KeyCopyResult {
	    copied: number[];
	    skipped: KeyCopySkip[];
	    notKept: number[];
	    same: number[];
	
	    static createFrom(source: any = {}) {
	        return new KeyCopyResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.copied = source["copied"];
	        this.skipped = this.convertValues(source["skipped"], KeyCopySkip);
	        this.notKept = source["notKept"];
	        this.same = source["same"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	
	
	export class KeyShareStep {
	    host: string;
	    port: number;
	    slot: number;
	    name: string;
	    action: string;
	    replaces?: string;
	    onSlot?: number;
	    error?: string;
	
	    static createFrom(source: any = {}) {
	        return new KeyShareStep(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.host = source["host"];
	        this.port = source["port"];
	        this.slot = source["slot"];
	        this.name = source["name"];
	        this.action = source["action"];
	        this.replaces = source["replaces"];
	        this.onSlot = source["onSlot"];
	        this.error = source["error"];
	    }
	}
	export class KeyShareTarget {
	    host: string;
	    port: number;
	    slot: number;
	
	    static createFrom(source: any = {}) {
	        return new KeyShareTarget(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.host = source["host"];
	        this.port = source["port"];
	        this.slot = source["slot"];
	    }
	}
	export class LibraryContainer {
	    id: string;
	    parentID: string;
	    title: string;
	    childCount: number;
	    albumArtURL: string;
	    class?: string;
	
	    static createFrom(source: any = {}) {
	        return new LibraryContainer(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.parentID = source["parentID"];
	        this.title = source["title"];
	        this.childCount = source["childCount"];
	        this.albumArtURL = source["albumArtURL"];
	        this.class = source["class"];
	    }
	}
	export class LibraryItem {
	    id: string;
	    parentID: string;
	    title: string;
	    artist: string;
	    album: string;
	    mimeType: string;
	    streamURL: string;
	    albumArtURL: string;
	    durationSec: number;
	    server?: string;
	    trackNumber?: number;
	    discNumber?: number;
	    sizeBytes?: number;
	
	    static createFrom(source: any = {}) {
	        return new LibraryItem(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.parentID = source["parentID"];
	        this.title = source["title"];
	        this.artist = source["artist"];
	        this.album = source["album"];
	        this.mimeType = source["mimeType"];
	        this.streamURL = source["streamURL"];
	        this.albumArtURL = source["albumArtURL"];
	        this.durationSec = source["durationSec"];
	        this.server = source["server"];
	        this.trackNumber = source["trackNumber"];
	        this.discNumber = source["discNumber"];
	        this.sizeBytes = source["sizeBytes"];
	    }
	}
	export class LibraryPage {
	    containers: LibraryContainer[];
	    items: LibraryItem[];
	    totalMatches: number;
	    returned: number;
	    containerClass?: string;
	
	    static createFrom(source: any = {}) {
	        return new LibraryPage(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.containers = this.convertValues(source["containers"], LibraryContainer);
	        this.items = this.convertValues(source["items"], LibraryItem);
	        this.totalMatches = source["totalMatches"];
	        this.returned = source["returned"];
	        this.containerClass = source["containerClass"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class LibraryRefusal {
	    address: string;
	    detail: string;
	
	    static createFrom(source: any = {}) {
	        return new LibraryRefusal(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.address = source["address"];
	        this.detail = source["detail"];
	    }
	}
	export class LibrarySearchResult {
	    items: LibraryItem[];
	    searched: number;
	    unanswered?: string[];
	    incomplete?: string[];
	    partial: boolean;
	
	    static createFrom(source: any = {}) {
	        return new LibrarySearchResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.items = this.convertValues(source["items"], LibraryItem);
	        this.searched = source["searched"];
	        this.unanswered = source["unanswered"];
	        this.incomplete = source["incomplete"];
	        this.partial = source["partial"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class LibraryServer {
	    udn: string;
	    friendlyName: string;
	    manufacturer: string;
	    modelName: string;
	    iconURL: string;
	    address: string;
	    manual: boolean;
	    notAnswering: boolean;
	    usbSpeaker?: string;
	    usbLabel?: string;
	    notOnSpeakers?: boolean;
	
	    static createFrom(source: any = {}) {
	        return new LibraryServer(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.udn = source["udn"];
	        this.friendlyName = source["friendlyName"];
	        this.manufacturer = source["manufacturer"];
	        this.modelName = source["modelName"];
	        this.iconURL = source["iconURL"];
	        this.address = source["address"];
	        this.manual = source["manual"];
	        this.notAnswering = source["notAnswering"];
	        this.usbSpeaker = source["usbSpeaker"];
	        this.usbLabel = source["usbLabel"];
	        this.notOnSpeakers = source["notOnSpeakers"];
	    }
	}
	export class LibraryUSBNotice {
	    speaker: string;
	    code: string;
	
	    static createFrom(source: any = {}) {
	        return new LibraryUSBNotice(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.speaker = source["speaker"];
	        this.code = source["code"];
	    }
	}
	export class LogExportRequest {
	    savePath: string;
	    boxHosts: string[];
	    anonymize: boolean;
	
	    static createFrom(source: any = {}) {
	        return new LogExportRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.savePath = source["savePath"];
	        this.boxHosts = source["boxHosts"];
	        this.anonymize = source["anonymize"];
	    }
	}
	export class LogExportResult {
	    savePath: string;
	    bytes: number;
	
	    static createFrom(source: any = {}) {
	        return new LogExportResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.savePath = source["savePath"];
	        this.bytes = source["bytes"];
	    }
	}
	export class OSUpdateHint {
	    pending: boolean;
	    platform: string;
	    previous?: string;
	    current?: string;
	
	    static createFrom(source: any = {}) {
	        return new OSUpdateHint(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.pending = source["pending"];
	        this.platform = source["platform"];
	        this.previous = source["previous"];
	        this.current = source["current"];
	    }
	}
	export class PairMember {
	    deviceID: string;
	    role: string;
	    ip: string;
	
	    static createFrom(source: any = {}) {
	        return new PairMember(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.deviceID = source["deviceID"];
	        this.role = source["role"];
	        this.ip = source["ip"];
	    }
	}
	export class PandoraStation {
	    name: string;
	    location: string;
	    type: string;
	    itemName?: string;
	    art?: string;
	    presetable: boolean;
	
	    static createFrom(source: any = {}) {
	        return new PandoraStation(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.location = source["location"];
	        this.type = source["type"];
	        this.itemName = source["itemName"];
	        this.art = source["art"];
	        this.presetable = source["presetable"];
	    }
	}
	export class PandoraStationList {
	    status: string;
	    stations: PandoraStation[];
	
	    static createFrom(source: any = {}) {
	        return new PandoraStationList(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.status = source["status"];
	        this.stations = this.convertValues(source["stations"], PandoraStation);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class PhoneAddress {
	    url: string;
	    name?: string;
	    addressUrl: string;
	    source: string;
	    note?: string;
	
	    static createFrom(source: any = {}) {
	        return new PhoneAddress(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.url = source["url"];
	        this.name = source["name"];
	        this.addressUrl = source["addressUrl"];
	        this.source = source["source"];
	        this.note = source["note"];
	    }
	}
	export class Preset {
	    slot: number;
	    name: string;
	    stream_url: string;
	    type: string;
	    art?: string;
	    bitrate?: number;
	    codec?: string;
	    uri?: string;
	    account?: string;
	    source?: string;
	    duration_sec?: number;
	    homepage?: string;
	    artist?: string;
	    album?: string;
	    shuffle?: boolean;
	    items?: number[];
	    repeat?: boolean;
	    native?: number[];
	    folder?: number[];
	    track?: number[];
	
	    static createFrom(source: any = {}) {
	        return new Preset(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.slot = source["slot"];
	        this.name = source["name"];
	        this.stream_url = source["stream_url"];
	        this.type = source["type"];
	        this.art = source["art"];
	        this.bitrate = source["bitrate"];
	        this.codec = source["codec"];
	        this.uri = source["uri"];
	        this.account = source["account"];
	        this.source = source["source"];
	        this.duration_sec = source["duration_sec"];
	        this.homepage = source["homepage"];
	        this.artist = source["artist"];
	        this.album = source["album"];
	        this.shuffle = source["shuffle"];
	        this.items = source["items"];
	        this.repeat = source["repeat"];
	        this.native = source["native"];
	        this.folder = source["folder"];
	        this.track = source["track"];
	    }
	}
	export class RadioSearchOpts {
	    q: string;
	    cc: string;
	    lang: string;
	    tag: string;
	    order: string;
	    limit: number;
	    offset: number;
	    onlyok: boolean;
	    top: boolean;
	
	    static createFrom(source: any = {}) {
	        return new RadioSearchOpts(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.q = source["q"];
	        this.cc = source["cc"];
	        this.lang = source["lang"];
	        this.tag = source["tag"];
	        this.order = source["order"];
	        this.limit = source["limit"];
	        this.offset = source["offset"];
	        this.onlyok = source["onlyok"];
	        this.top = source["top"];
	    }
	}
	export class RadioSearchResult {
	    stations: radiobrowser.Station[];
	    relaxed: boolean;
	
	    static createFrom(source: any = {}) {
	        return new RadioSearchResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.stations = this.convertValues(source["stations"], radiobrowser.Station);
	        this.relaxed = source["relaxed"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class RecentItem {
	    ts: string;
	    source: string;
	    cardKey: string;
	    cardName: string;
	    cardArt: string;
	    cardURL: string;
	    track: string;
	    account: string;
	    homepage: string;
	    mime?: string;
	    durationSec?: number;
	    artist?: string;
	    album?: string;
	
	    static createFrom(source: any = {}) {
	        return new RecentItem(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.ts = source["ts"];
	        this.source = source["source"];
	        this.cardKey = source["cardKey"];
	        this.cardName = source["cardName"];
	        this.cardArt = source["cardArt"];
	        this.cardURL = source["cardURL"];
	        this.track = source["track"];
	        this.account = source["account"];
	        this.homepage = source["homepage"];
	        this.mime = source["mime"];
	        this.durationSec = source["durationSec"];
	        this.artist = source["artist"];
	        this.album = source["album"];
	    }
	}
	export class RestartPlan {
	    mode: string;
	    chassis: string;
	    agentVersion: string;
	    reason: string;
	
	    static createFrom(source: any = {}) {
	        return new RestartPlan(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.mode = source["mode"];
	        this.chassis = source["chassis"];
	        this.agentVersion = source["agentVersion"];
	        this.reason = source["reason"];
	    }
	}
	export class ResumeSpeaker {
	    host: string;
	    port: number;
	    name: string;
	    target: string;
	
	    static createFrom(source: any = {}) {
	        return new ResumeSpeaker(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.host = source["host"];
	        this.port = source["port"];
	        this.name = source["name"];
	        this.target = source["target"];
	    }
	}
	export class SavedPair {
	    id: string;
	    name: string;
	    masterDeviceID: string;
	    members: PairMember[];
	    // Go type: time
	    savedAt: any;
	
	    static createFrom(source: any = {}) {
	        return new SavedPair(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.masterDeviceID = source["masterDeviceID"];
	        this.members = this.convertValues(source["members"], PairMember);
	        this.savedAt = this.convertValues(source["savedAt"], null);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class SavedPlaying {
	    kind: string;
	    name: string;
	
	    static createFrom(source: any = {}) {
	        return new SavedPlaying(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.kind = source["kind"];
	        this.name = source["name"];
	    }
	}
	export class SavedSongsBox {
	    host: string;
	    port: number;
	    name: string;
	
	    static createFrom(source: any = {}) {
	        return new SavedSongsBox(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.host = source["host"];
	        this.port = source["port"];
	        this.name = source["name"];
	    }
	}
	export class SavedSongsList {
	    songs: savedsongs.Song[];
	    max: number;
	    warnAt: number;
	    supported: number;
	    unanswered: string[];
	
	    static createFrom(source: any = {}) {
	        return new SavedSongsList(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.songs = this.convertValues(source["songs"], savedsongs.Song);
	        this.max = source["max"];
	        this.warnAt = source["warnAt"];
	        this.supported = source["supported"];
	        this.unanswered = source["unanswered"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class SetupAPProbe {
	    box: BoxInfo;
	    found: boolean;
	
	    static createFrom(source: any = {}) {
	        return new SetupAPProbe(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.box = this.convertValues(source["box"], BoxInfo);
	        this.found = source["found"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class SetupAPPushResult {
	    step: string;
	    message: string;
	    ok: boolean;
	    logTail: string[];
	
	    static createFrom(source: any = {}) {
	        return new SetupAPPushResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.step = source["step"];
	        this.message = source["message"];
	        this.ok = source["ok"];
	        this.logTail = source["logTail"];
	    }
	}
	export class SkippedSpeaker {
	    box: BoxInfo;
	    reason: string;
	
	    static createFrom(source: any = {}) {
	        return new SkippedSpeaker(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.box = this.convertValues(source["box"], BoxInfo);
	        this.reason = source["reason"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class SpeakerCheck {
	    host: string;
	    verdict: string;
	    adviceKey: string;
	    pcNetworks: string;
	    summary: string;
	    error?: string;
	    pcMayBlock?: boolean;
	
	    static createFrom(source: any = {}) {
	        return new SpeakerCheck(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.host = source["host"];
	        this.verdict = source["verdict"];
	        this.adviceKey = source["adviceKey"];
	        this.pcNetworks = source["pcNetworks"];
	        this.summary = source["summary"];
	        this.error = source["error"];
	        this.pcMayBlock = source["pcMayBlock"];
	    }
	}
	export class SpotifyBlockedAccount {
	    account: string;
	    kind: string;
	    free?: boolean;
	    premium?: boolean;
	    keysPlay?: boolean;
	
	    static createFrom(source: any = {}) {
	        return new SpotifyBlockedAccount(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.account = source["account"];
	        this.kind = source["kind"];
	        this.free = source["free"];
	        this.premium = source["premium"];
	        this.keysPlay = source["keysPlay"];
	    }
	}
	export class SpotifyHeldLogin {
	    account: string;
	    active: boolean;
	    name?: string;
	    plan?: string;
	
	    static createFrom(source: any = {}) {
	        return new SpotifyHeldLogin(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.account = source["account"];
	        this.active = source["active"];
	        this.name = source["name"];
	        this.plan = source["plan"];
	    }
	}
	export class SpotifyPlayModes {
	    shuffle: boolean;
	    repeat: string;
	
	    static createFrom(source: any = {}) {
	        return new SpotifyPlayModes(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.shuffle = source["shuffle"];
	        this.repeat = source["repeat"];
	    }
	}
	export class SpotifyNow {
	    bitrate: number;
	    track: string;
	    artist: string;
	    cover: string;
	    context: string;
	    trackUri?: string;
	    albumUri?: string;
	    account: string;
	    accountNames?: Record<string, string>;
	    premiumRequired: boolean;
	    audioKeyRefused: boolean;
	    accountRefused: boolean;
	    accountRefusedName?: string;
	    blockedAccounts?: SpotifyBlockedAccount[];
	    keySaveGate: boolean;
	    canRecall?: boolean;
	    savedLoginBlocked?: string;
	    product: string;
	    playModes?: SpotifyPlayModes;
	
	    static createFrom(source: any = {}) {
	        return new SpotifyNow(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.bitrate = source["bitrate"];
	        this.track = source["track"];
	        this.artist = source["artist"];
	        this.cover = source["cover"];
	        this.context = source["context"];
	        this.trackUri = source["trackUri"];
	        this.albumUri = source["albumUri"];
	        this.account = source["account"];
	        this.accountNames = source["accountNames"];
	        this.premiumRequired = source["premiumRequired"];
	        this.audioKeyRefused = source["audioKeyRefused"];
	        this.accountRefused = source["accountRefused"];
	        this.accountRefusedName = source["accountRefusedName"];
	        this.blockedAccounts = this.convertValues(source["blockedAccounts"], SpotifyBlockedAccount);
	        this.keySaveGate = source["keySaveGate"];
	        this.canRecall = source["canRecall"];
	        this.savedLoginBlocked = source["savedLoginBlocked"];
	        this.product = source["product"];
	        this.playModes = this.convertValues(source["playModes"], SpotifyPlayModes);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	
	export class SpotifyQualityState {
	    ok: boolean;
	    bitrate: number;
	    pending: boolean;
	    applied: boolean;
	    autoSupported: boolean;
	    choice: number;
	    reason: string;
	
	    static createFrom(source: any = {}) {
	        return new SpotifyQualityState(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.ok = source["ok"];
	        this.bitrate = source["bitrate"];
	        this.pending = source["pending"];
	        this.applied = source["applied"];
	        this.autoSupported = source["autoSupported"];
	        this.choice = source["choice"];
	        this.reason = source["reason"];
	    }
	}
	export class SpotifyStoredLogin {
	    host: string;
	    account: string;
	    accounts?: SpotifyHeldLogin[];
	    all: boolean;
	
	    static createFrom(source: any = {}) {
	        return new SpotifyStoredLogin(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.host = source["host"];
	        this.account = source["account"];
	        this.accounts = this.convertValues(source["accounts"], SpotifyHeldLogin);
	        this.all = source["all"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class SpotifySyncTarget {
	    host: string;
	    port: number;
	    name: string;
	
	    static createFrom(source: any = {}) {
	        return new SpotifySyncTarget(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.host = source["host"];
	        this.port = source["port"];
	        this.name = source["name"];
	    }
	}
	export class StereoInstallCheck {
	    known: boolean;
	    paired: boolean;
	    pair: SavedPair;
	    status: string;
	    partnerIP: string;
	    partnerOnline: boolean;
	    partnerHasSTR: boolean;
	
	    static createFrom(source: any = {}) {
	        return new StereoInstallCheck(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.known = source["known"];
	        this.paired = source["paired"];
	        this.pair = this.convertValues(source["pair"], SavedPair);
	        this.status = source["status"];
	        this.partnerIP = source["partnerIP"];
	        this.partnerOnline = source["partnerOnline"];
	        this.partnerHasSTR = source["partnerHasSTR"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class StickFirmwareGate {
	    blocked: boolean;
	    firmware: string;
	    model: string;
	    moduleType: string;
	    variant: string;
	    source?: string;
	
	    static createFrom(source: any = {}) {
	        return new StickFirmwareGate(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.blocked = source["blocked"];
	        this.firmware = source["firmware"];
	        this.model = source["model"];
	        this.moduleType = source["moduleType"];
	        this.variant = source["variant"];
	        this.source = source["source"];
	    }
	}
	export class StoragePreflight {
	    tight: boolean;
	    freeBytes: number;
	    needBytes: number;
	    reclaimableBytes: number;
	    conflictingMod?: string;
	    foreignCloudURL?: string;
	    foreignDirs?: string;
	
	    static createFrom(source: any = {}) {
	        return new StoragePreflight(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.tight = source["tight"];
	        this.freeBytes = source["freeBytes"];
	        this.needBytes = source["needBytes"];
	        this.reclaimableBytes = source["reclaimableBytes"];
	        this.conflictingMod = source["conflictingMod"];
	        this.foreignCloudURL = source["foreignCloudURL"];
	        this.foreignDirs = source["foreignDirs"];
	    }
	}
	export class StreamSourcePlayback {
	    streamURL: string;
	    title: string;
	
	    static createFrom(source: any = {}) {
	        return new StreamSourcePlayback(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.streamURL = source["streamURL"];
	        this.title = source["title"];
	    }
	}
	export class StreamSourceStation {
	    id: string;
	    name: string;
	    stream_type?: string;
	
	    static createFrom(source: any = {}) {
	        return new StreamSourceStation(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.stream_type = source["stream_type"];
	    }
	}
	export class StreamTitleState {
	    title: string;
	    swapped: boolean;
	
	    static createFrom(source: any = {}) {
	        return new StreamTitleState(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.title = source["title"];
	        this.swapped = source["swapped"];
	    }
	}
	export class StreamURLKind {
	    kind: string;
	    contentType: string;
	    status: number;
	
	    static createFrom(source: any = {}) {
	        return new StreamURLKind(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.kind = source["kind"];
	        this.contentType = source["contentType"];
	        this.status = source["status"];
	    }
	}
	export class TrackDelivery {
	    delivered: boolean;
	    known: boolean;
	    status: number;
	    detail?: string;
	
	    static createFrom(source: any = {}) {
	        return new TrackDelivery(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.delivered = source["delivered"];
	        this.known = source["known"];
	        this.status = source["status"];
	        this.detail = source["detail"];
	    }
	}
	export class TrackPos {
	    positionSec: number;
	    durationSec: number;
	    seekable: boolean;
	    clock: string;
	
	    static createFrom(source: any = {}) {
	        return new TrackPos(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.positionSec = source["positionSec"];
	        this.durationSec = source["durationSec"];
	        this.seekable = source["seekable"];
	        this.clock = source["clock"];
	    }
	}
	export class TrueFactoryResetResult {
	    step: string;
	    ok: boolean;
	    message: string;
	    log: string;
	    wipedFiles: string[];
	    buttonReset?: boolean;
	    removed?: boolean;
	
	    static createFrom(source: any = {}) {
	        return new TrueFactoryResetResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.step = source["step"];
	        this.ok = source["ok"];
	        this.message = source["message"];
	        this.log = source["log"];
	        this.wipedFiles = source["wipedFiles"];
	        this.buttonReset = source["buttonReset"];
	        this.removed = source["removed"];
	    }
	}
	export class UninstallSTRResult {
	    step: string;
	    ok: boolean;
	    stickPresent: boolean;
	    message: string;
	    log: string;
	    removedFiles: string[];
	    incomplete: boolean;
	    leftoverFiles: string[];
	    stillInstalled: boolean;
	    boseRestore?: string;
	
	    static createFrom(source: any = {}) {
	        return new UninstallSTRResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.step = source["step"];
	        this.ok = source["ok"];
	        this.stickPresent = source["stickPresent"];
	        this.message = source["message"];
	        this.log = source["log"];
	        this.removedFiles = source["removedFiles"];
	        this.incomplete = source["incomplete"];
	        this.leftoverFiles = source["leftoverFiles"];
	        this.stillInstalled = source["stillInstalled"];
	        this.boseRestore = source["boseRestore"];
	    }
	}
	export class UpdateAllPlan {
	    updates: BoxInfo[];
	    engines: BoxInfo[];
	    current: BoxInfo[];
	    skipped: SkippedSpeaker[];
	    tightStorage?: string[];
	    storage?: Record<string, StoragePreflight>;
	
	    static createFrom(source: any = {}) {
	        return new UpdateAllPlan(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.updates = this.convertValues(source["updates"], BoxInfo);
	        this.engines = this.convertValues(source["engines"], BoxInfo);
	        this.current = this.convertValues(source["current"], BoxInfo);
	        this.skipped = this.convertValues(source["skipped"], SkippedSpeaker);
	        this.tightStorage = source["tightStorage"];
	        this.storage = this.convertValues(source["storage"], StoragePreflight, true);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class UpdateAsset {
	    version: string;
	    sha256: string;
	    url: string;
	    filename: string;
	    autoInstall: boolean;
	
	    static createFrom(source: any = {}) {
	        return new UpdateAsset(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.version = source["version"];
	        this.sha256 = source["sha256"];
	        this.url = source["url"];
	        this.filename = source["filename"];
	        this.autoInstall = source["autoInstall"];
	    }
	}
	
	export class UpdateResumePlan {
	    engines: FleetTarget[];
	    unfinished: ResumeSpeaker[];
	
	    static createFrom(source: any = {}) {
	        return new UpdateResumePlan(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.engines = this.convertValues(source["engines"], FleetTarget);
	        this.unfinished = this.convertValues(source["unfinished"], ResumeSpeaker);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class WiFiCopyResult {
	    stored: boolean;
	    reason: string;
	    note: boolean;
	
	    static createFrom(source: any = {}) {
	        return new WiFiCopyResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.stored = source["stored"];
	        this.reason = source["reason"];
	        this.note = source["note"];
	    }
	}
	export class WingetUpdateResult {
	    started: boolean;
	    fallback: boolean;
	    command: string;
	    reason: string;
	
	    static createFrom(source: any = {}) {
	        return new WingetUpdateResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.started = source["started"];
	        this.fallback = source["fallback"];
	        this.command = source["command"];
	        this.reason = source["reason"];
	    }
	}
	export class WingetUpgradeFailure {
	    failed: boolean;
	    exitCode: string;
	    command: string;
	
	    static createFrom(source: any = {}) {
	        return new WingetUpgradeFailure(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.failed = source["failed"];
	        this.exitCode = source["exitCode"];
	        this.command = source["command"];
	    }
	}
	export class Wish {
	    number: number;
	    title: string;
	    url: string;
	    votes: number;
	    titles?: Record<string, string>;
	    doneAt?: string;
	    version?: string;
	
	    static createFrom(source: any = {}) {
	        return new Wish(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.number = source["number"];
	        this.title = source["title"];
	        this.url = source["url"];
	        this.votes = source["votes"];
	        this.titles = source["titles"];
	        this.doneAt = source["doneAt"];
	        this.version = source["version"];
	    }
	}
	export class WishList {
	    ok: boolean;
	    updatedAt: string;
	    voteUrl: string;
	    suggestUrl: string;
	    wishes: Wish[];
	    done: Wish[];
	
	    static createFrom(source: any = {}) {
	        return new WishList(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.ok = source["ok"];
	        this.updatedAt = source["updatedAt"];
	        this.voteUrl = source["voteUrl"];
	        this.suggestUrl = source["suggestUrl"];
	        this.wishes = this.convertValues(source["wishes"], Wish);
	        this.done = this.convertValues(source["done"], Wish);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class ZoneMember {
	    deviceID: string;
	    ip: string;
	
	    static createFrom(source: any = {}) {
	        return new ZoneMember(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.deviceID = source["deviceID"];
	        this.ip = source["ip"];
	    }
	}
	export class ZoneSpec {
	    master: ZoneMember;
	    slaves: ZoneMember[];
	    name: string;
	    stereo: boolean;
	    mode: string;
	    permanent: boolean;
	    defineOnly: boolean;
	
	    static createFrom(source: any = {}) {
	        return new ZoneSpec(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.master = this.convertValues(source["master"], ZoneMember);
	        this.slaves = this.convertValues(source["slaves"], ZoneMember);
	        this.name = source["name"];
	        this.stereo = source["stereo"];
	        this.mode = source["mode"];
	        this.permanent = source["permanent"];
	        this.defineOnly = source["defineOnly"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}

}

export namespace radiobrowser {
	
	export class Language {
	    name: string;
	    iso_639: string;
	    stationcount: number;
	
	    static createFrom(source: any = {}) {
	        return new Language(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.iso_639 = source["iso_639"];
	        this.stationcount = source["stationcount"];
	    }
	}
	export class Station {
	    stationuuid: string;
	    name: string;
	    url: string;
	    url_resolved: string;
	    favicon: string;
	    site_favicon?: string;
	    homepage: string;
	    tags: string;
	    country: string;
	    countrycode: string;
	    language: string;
	    state: string;
	    codec: string;
	    bitrate: number;
	    hls: number;
	    votes: number;
	    clickcount: number;
	    clicktrend: number;
	    lastcheckok: number;
	    lastchecktime: string;
	
	    static createFrom(source: any = {}) {
	        return new Station(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.stationuuid = source["stationuuid"];
	        this.name = source["name"];
	        this.url = source["url"];
	        this.url_resolved = source["url_resolved"];
	        this.favicon = source["favicon"];
	        this.site_favicon = source["site_favicon"];
	        this.homepage = source["homepage"];
	        this.tags = source["tags"];
	        this.country = source["country"];
	        this.countrycode = source["countrycode"];
	        this.language = source["language"];
	        this.state = source["state"];
	        this.codec = source["codec"];
	        this.bitrate = source["bitrate"];
	        this.hls = source["hls"];
	        this.votes = source["votes"];
	        this.clickcount = source["clickcount"];
	        this.clicktrend = source["clicktrend"];
	        this.lastcheckok = source["lastcheckok"];
	        this.lastchecktime = source["lastchecktime"];
	    }
	}
	export class Tag {
	    name: string;
	    stationcount: number;
	
	    static createFrom(source: any = {}) {
	        return new Tag(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.stationcount = source["stationcount"];
	    }
	}

}

export namespace savedsongs {
	
	export class Song {
	    id: string;
	    artist?: string;
	    title: string;
	    raw?: string;
	    station?: string;
	    cardKey?: string;
	    album?: string;
	    source: string;
	    url?: string;
	    mime?: string;
	    durationSec?: number;
	    art?: string;
	    speaker?: string;
	    ts: number;
	
	    static createFrom(source: any = {}) {
	        return new Song(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.artist = source["artist"];
	        this.title = source["title"];
	        this.raw = source["raw"];
	        this.station = source["station"];
	        this.cardKey = source["cardKey"];
	        this.album = source["album"];
	        this.source = source["source"];
	        this.url = source["url"];
	        this.mime = source["mime"];
	        this.durationSec = source["durationSec"];
	        this.art = source["art"];
	        this.speaker = source["speaker"];
	        this.ts = source["ts"];
	    }
	}

}

export namespace sticksetup {
	
	export class Drive {
	    path: string;
	    label: string;
	    totalBytes: number;
	    freeBytes: number;
	    filesystem: string;
	    removable: boolean;
	    hasStick: boolean;
	    description: string;
	
	    static createFrom(source: any = {}) {
	        return new Drive(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.path = source["path"];
	        this.label = source["label"];
	        this.totalBytes = source["totalBytes"];
	        this.freeBytes = source["freeBytes"];
	        this.filesystem = source["filesystem"];
	        this.removable = source["removable"];
	        this.hasStick = source["hasStick"];
	        this.description = source["description"];
	    }
	}
	export class StickCheck {
	    ok: boolean;
	    path: string;
	    filesystem: string;
	    totalBytes: number;
	    isFat32: boolean;
	    bigEnough: boolean;
	    writable: boolean;
	    reason: string;
	    detail?: string;
	    freeBytes: number;
	    clusterBytes: number;
	    tooLarge: boolean;
	    clusterTooBig: boolean;
	    existingFirmwareBytes: number;
	    otherFiles: boolean;
	    strPayloadBytes: number;
	
	    static createFrom(source: any = {}) {
	        return new StickCheck(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.ok = source["ok"];
	        this.path = source["path"];
	        this.filesystem = source["filesystem"];
	        this.totalBytes = source["totalBytes"];
	        this.isFat32 = source["isFat32"];
	        this.bigEnough = source["bigEnough"];
	        this.writable = source["writable"];
	        this.reason = source["reason"];
	        this.detail = source["detail"];
	        this.freeBytes = source["freeBytes"];
	        this.clusterBytes = source["clusterBytes"];
	        this.tooLarge = source["tooLarge"];
	        this.clusterTooBig = source["clusterTooBig"];
	        this.existingFirmwareBytes = source["existingFirmwareBytes"];
	        this.otherFiles = source["otherFiles"];
	        this.strPayloadBytes = source["strPayloadBytes"];
	    }
	}
	export class StickConfigs {
	    wlanSSID: string;
	    wlanPass: string;
	    region: string;
	    name: string;
	    locale: string;
	
	    static createFrom(source: any = {}) {
	        return new StickConfigs(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.wlanSSID = source["wlanSSID"];
	        this.wlanPass = source["wlanPass"];
	        this.region = source["region"];
	        this.name = source["name"];
	        this.locale = source["locale"];
	    }
	}

}

export namespace wifiprofiles {
	
	export class Profile {
	    ssid: string;
	    hasPass: boolean;
	    source: string;
	
	    static createFrom(source: any = {}) {
	        return new Profile(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.ssid = source["ssid"];
	        this.hasPass = source["hasPass"];
	        this.source = source["source"];
	    }
	}

}

