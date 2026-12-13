export namespace main {
	
	export class TunnelStatus {
	    running: boolean;
	    connected: boolean;
	    peerNode: string;
	    protocol: string;
	    targetAddress: string;
	    localAddress: string;
	    startedAt?: string;
	    log?: string;
	
	    static createFrom(source: any = {}) {
	        return new TunnelStatus(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.running = source["running"];
	        this.connected = source["connected"];
	        this.peerNode = source["peerNode"];
	        this.protocol = source["protocol"];
	        this.targetAddress = source["targetAddress"];
	        this.localAddress = source["localAddress"];
	        this.startedAt = source["startedAt"];
	        this.log = source["log"];
	    }
	}
	export class Peer {
	    id: string;
	    name: string;
	    nodeName: string;
	    protocol: string;
	    host: string;
	    port: number;
	    localPort: number;
	
	    static createFrom(source: any = {}) {
	        return new Peer(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.nodeName = source["nodeName"];
	        this.protocol = source["protocol"];
	        this.host = source["host"];
	        this.port = source["port"];
	        this.localPort = source["localPort"];
	    }
	}
	export class Settings {
	    nodeName: string;
	    token: string;
	    openP2pPath: string;
	    startOnBoot: boolean;
	    peers: Peer[];
	
	    static createFrom(source: any = {}) {
	        return new Settings(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.nodeName = source["nodeName"];
	        this.token = source["token"];
	        this.openP2pPath = source["openP2pPath"];
	        this.startOnBoot = source["startOnBoot"];
	        this.peers = this.convertValues(source["peers"], Peer);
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
	export class AppState {
	    settings: Settings;
	    hasToken: boolean;
	    openP2pInstalled: boolean;
	    openP2pVersion: string;
	    tunnel?: TunnelStatus;
	    host?: TunnelStatus;
	    platform: string;
	    startupNotice?: string;
	
	    static createFrom(source: any = {}) {
	        return new AppState(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.settings = this.convertValues(source["settings"], Settings);
	        this.hasToken = source["hasToken"];
	        this.openP2pInstalled = source["openP2pInstalled"];
	        this.openP2pVersion = source["openP2pVersion"];
	        this.tunnel = this.convertValues(source["tunnel"], TunnelStatus);
	        this.host = this.convertValues(source["host"], TunnelStatus);
	        this.platform = source["platform"];
	        this.startupNotice = source["startupNotice"];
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
	export class ConnectRequest {
	    peerNode: string;
	    protocol: string;
	    targetHost: string;
	    targetPort: number;
	    localPort: number;
	
	    static createFrom(source: any = {}) {
	        return new ConnectRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.peerNode = source["peerNode"];
	        this.protocol = source["protocol"];
	        this.targetHost = source["targetHost"];
	        this.targetPort = source["targetPort"];
	        this.localPort = source["localPort"];
	    }
	}
	
	
	export class TransferRequest {
	    peerId: string;
	    direction: string;
	    username: string;
	    password: string;
	    localPath: string;
	    remotePath: string;
	    trustedFingerprint: string;
	
	    static createFrom(source: any = {}) {
	        return new TransferRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.peerId = source["peerId"];
	        this.direction = source["direction"];
	        this.username = source["username"];
	        this.password = source["password"];
	        this.localPath = source["localPath"];
	        this.remotePath = source["remotePath"];
	        this.trustedFingerprint = source["trustedFingerprint"];
	    }
	}
	export class TransferResult {
	    fileName: string;
	    bytes: number;
	    remotePath: string;
	    direction: string;
	
	    static createFrom(source: any = {}) {
	        return new TransferResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.fileName = source["fileName"];
	        this.bytes = source["bytes"];
	        this.remotePath = source["remotePath"];
	        this.direction = source["direction"];
	    }
	}

}

