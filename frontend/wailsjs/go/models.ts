export namespace agent {
	
	export class Detection {
	    id: string;
	    path: string;
	    version: string;
	    note: string;
	
	    static createFrom(source: any = {}) {
	        return new Detection(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.path = source["path"];
	        this.version = source["version"];
	        this.note = source["note"];
	    }
	}
	export class Event {
	    type: string;
	    text?: string;
	    tool?: string;
	    detail?: string;
	    turn?: number;
	
	    static createFrom(source: any = {}) {
	        return new Event(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.type = source["type"];
	        this.text = source["text"];
	        this.tool = source["tool"];
	        this.detail = source["detail"];
	        this.turn = source["turn"];
	    }
	}

}

export namespace main {
	
	export class CitationResult {
	    file: string;
	    line: number;
	    status: string;
	    lines: number;
	    resolved?: string;
	
	    static createFrom(source: any = {}) {
	        return new CitationResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.file = source["file"];
	        this.line = source["line"];
	        this.status = source["status"];
	        this.lines = source["lines"];
	        this.resolved = source["resolved"];
	    }
	}
	export class CitationReport {
	    sha: string;
	    sha_known: boolean;
	    total: number;
	    ok: number;
	    broken: number;
	    unverified: number;
	    results: CitationResult[];
	
	    static createFrom(source: any = {}) {
	        return new CitationReport(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.sha = source["sha"];
	        this.sha_known = source["sha_known"];
	        this.total = source["total"];
	        this.ok = source["ok"];
	        this.broken = source["broken"];
	        this.unverified = source["unverified"];
	        this.results = this.convertValues(source["results"], CitationResult);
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
	
	export class FileMention {
	    report_id: string;
	    title: string;
	    module_id: string;
	    sha: string;
	    // Go type: time
	    created_at: any;
	    cite: string;
	    line: number;
	    snippet: string;
	
	    static createFrom(source: any = {}) {
	        return new FileMention(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.report_id = source["report_id"];
	        this.title = source["title"];
	        this.module_id = source["module_id"];
	        this.sha = source["sha"];
	        this.created_at = this.convertValues(source["created_at"], null);
	        this.cite = source["cite"];
	        this.line = source["line"];
	        this.snippet = source["snippet"];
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
	export class FileIndexEntry {
	    path: string;
	    count: number;
	    reports: number;
	    mentions: FileMention[];
	
	    static createFrom(source: any = {}) {
	        return new FileIndexEntry(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.path = source["path"];
	        this.count = source["count"];
	        this.reports = source["reports"];
	        this.mentions = this.convertValues(source["mentions"], FileMention);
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
	export class FileIndex {
	    entries: FileIndexEntry[];
	    partial: boolean;
	
	    static createFrom(source: any = {}) {
	        return new FileIndex(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.entries = this.convertValues(source["entries"], FileIndexEntry);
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
	
	
	export class FileView {
	    path: string;
	    sha: string;
	    exists: boolean;
	    commit_known: boolean;
	    truncated: boolean;
	    max_bytes: number;
	    content: string;
	
	    static createFrom(source: any = {}) {
	        return new FileView(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.path = source["path"];
	        this.sha = source["sha"];
	        this.exists = source["exists"];
	        this.commit_known = source["commit_known"];
	        this.truncated = source["truncated"];
	        this.max_bytes = source["max_bytes"];
	        this.content = source["content"];
	    }
	}
	export class ModuleEdit {
	    path: string;
	    created: boolean;
	    origin: string;
	
	    static createFrom(source: any = {}) {
	        return new ModuleEdit(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.path = source["path"];
	        this.created = source["created"];
	        this.origin = source["origin"];
	    }
	}
	export class ModuleReload {
	    total: number;
	    global: number;
	
	    static createFrom(source: any = {}) {
	        return new ModuleReload(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.total = source["total"];
	        this.global = source["global"];
	    }
	}
	export class ProjectInfo {
	    id: string;
	    name: string;
	    path: string;
	    // Go type: time
	    added_at: any;
	    head_sha: string;
	    missing?: boolean;
	
	    static createFrom(source: any = {}) {
	        return new ProjectInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.path = source["path"];
	        this.added_at = this.convertValues(source["added_at"], null);
	        this.head_sha = source["head_sha"];
	        this.missing = source["missing"];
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
	export class PublishedReport {
	    name: string;
	    module_id: string;
	    sha: string;
	    date: string;
	    provenance_ok: boolean;
	    body?: string;
	    unverified?: boolean;
	    behind: number;
	    sha_known: boolean;
	    truncated: boolean;
	    title: string;
	    path: string;
	    skipped?: number;
	    unreadable?: boolean;
	
	    static createFrom(source: any = {}) {
	        return new PublishedReport(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.module_id = source["module_id"];
	        this.sha = source["sha"];
	        this.date = source["date"];
	        this.provenance_ok = source["provenance_ok"];
	        this.body = source["body"];
	        this.unverified = source["unverified"];
	        this.behind = source["behind"];
	        this.sha_known = source["sha_known"];
	        this.truncated = source["truncated"];
	        this.title = source["title"];
	        this.path = source["path"];
	        this.skipped = source["skipped"];
	        this.unreadable = source["unreadable"];
	    }
	}
	export class RepoInfo {
	    branches: string[];
	    current: string;
	    commits: project.Commit[];
	    default_base?: string;
	
	    static createFrom(source: any = {}) {
	        return new RepoInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.branches = source["branches"];
	        this.current = source["current"];
	        this.commits = this.convertValues(source["commits"], project.Commit);
	        this.default_base = source["default_base"];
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
	export class ReportBody {
	    meta: report.Meta;
	    body: string;
	
	    static createFrom(source: any = {}) {
	        return new ReportBody(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.meta = this.convertValues(source["meta"], report.Meta);
	        this.body = source["body"];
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
	export class ReviewRange {
	    from: string;
	    count: number;
	
	    static createFrom(source: any = {}) {
	        return new ReviewRange(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.from = source["from"];
	        this.count = source["count"];
	    }
	}
	export class SearchHit {
	    report_id: string;
	    title: string;
	    module_id: string;
	    line: number;
	    snippet: string;
	
	    static createFrom(source: any = {}) {
	        return new SearchHit(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.report_id = source["report_id"];
	        this.title = source["title"];
	        this.module_id = source["module_id"];
	        this.line = source["line"];
	        this.snippet = source["snippet"];
	    }
	}
	export class SearchResult {
	    hits: SearchHit[];
	    partial: boolean;
	
	    static createFrom(source: any = {}) {
	        return new SearchResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.hits = this.convertValues(source["hits"], SearchHit);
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
	export class Settings {
	    default_agent: string;
	    max_concurrent_runs: number;
	    max_run_minutes: number;
	    max_runs_per_module: number;
	    max_spend_usd_per_session: number;
	    max_spend_usd_per_month: number;
	    max_turns_per_run: number;
	    notify_in_background: boolean;
	    editor_command: string;
	    claude_path: string;
	    codex_path: string;
	    agent_models: Record<string, string>;
	    agents: string[];
	    max_concurrency: number;
	    max_turn_limit: number;
	
	    static createFrom(source: any = {}) {
	        return new Settings(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.default_agent = source["default_agent"];
	        this.max_concurrent_runs = source["max_concurrent_runs"];
	        this.max_run_minutes = source["max_run_minutes"];
	        this.max_runs_per_module = source["max_runs_per_module"];
	        this.max_spend_usd_per_session = source["max_spend_usd_per_session"];
	        this.max_spend_usd_per_month = source["max_spend_usd_per_month"];
	        this.max_turns_per_run = source["max_turns_per_run"];
	        this.notify_in_background = source["notify_in_background"];
	        this.editor_command = source["editor_command"];
	        this.claude_path = source["claude_path"];
	        this.codex_path = source["codex_path"];
	        this.agent_models = source["agent_models"];
	        this.agents = source["agents"];
	        this.max_concurrency = source["max_concurrency"];
	        this.max_turn_limit = source["max_turn_limit"];
	    }
	}
	export class SpendStatus {
	    spent_usd: number;
	    cap_usd: number;
	    month_cap_usd: number;
	    tokens_in: number;
	    tokens_out: number;
	    tokens_cached: number;
	    ledger_all_usd?: number;
	    ledger_month_usd?: number;
	    ledger_since?: string;
	
	    static createFrom(source: any = {}) {
	        return new SpendStatus(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.spent_usd = source["spent_usd"];
	        this.cap_usd = source["cap_usd"];
	        this.month_cap_usd = source["month_cap_usd"];
	        this.tokens_in = source["tokens_in"];
	        this.tokens_out = source["tokens_out"];
	        this.tokens_cached = source["tokens_cached"];
	        this.ledger_all_usd = source["ledger_all_usd"];
	        this.ledger_month_usd = source["ledger_month_usd"];
	        this.ledger_since = source["ledger_since"];
	    }
	}
	export class Staleness {
	    latest_sha: string;
	    head_sha: string;
	    behind: number;
	    ahead: number;
	    total_reports: number;
	    stale_reports: number;
	    stale_shas: string[];
	    unverified_reports: number;
	    unverified_shas: string[];
	    latest_gone: boolean;
	
	    static createFrom(source: any = {}) {
	        return new Staleness(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.latest_sha = source["latest_sha"];
	        this.head_sha = source["head_sha"];
	        this.behind = source["behind"];
	        this.ahead = source["ahead"];
	        this.total_reports = source["total_reports"];
	        this.stale_reports = source["stale_reports"];
	        this.stale_shas = source["stale_shas"];
	        this.unverified_reports = source["unverified_reports"];
	        this.unverified_shas = source["unverified_shas"];
	        this.latest_gone = source["latest_gone"];
	    }
	}

}

export namespace module {
	
	export class Check {
	    file: string;
	    layer: string;
	    id: string;
	    name: string;
	    ok: boolean;
	    problems: string[];
	    notes: string[];
	
	    static createFrom(source: any = {}) {
	        return new Check(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.file = source["file"];
	        this.layer = source["layer"];
	        this.id = source["id"];
	        this.name = source["name"];
	        this.ok = source["ok"];
	        this.problems = source["problems"];
	        this.notes = source["notes"];
	    }
	}
	export class ParamSpec {
	    name: string;
	    label: string;
	    type: string;
	    default: string;
	    options?: string[];
	    required: boolean;
	
	    static createFrom(source: any = {}) {
	        return new ParamSpec(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.label = source["label"];
	        this.type = source["type"];
	        this.default = source["default"];
	        this.options = source["options"];
	        this.required = source["required"];
	    }
	}
	export class ReportDecl {
	    id: string;
	    title: string;
	    kind: string;
	
	    static createFrom(source: any = {}) {
	        return new ReportDecl(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.title = source["title"];
	        this.kind = source["kind"];
	    }
	}
	export class Spec {
	    id: string;
	    name: string;
	    description: string;
	    kind: string;
	    category: string;
	    weight: number;
	    enabled: boolean;
	    params: ParamSpec[];
	    feeds: string[];
	    allowed_tools: string[];
	    reports: ReportDecl[];
	    subject_param: string;
	    subject_params: string[];
	    subject_from: string;
	    file_param: string;
	    origin: string;
	    overrides?: string;
	
	    static createFrom(source: any = {}) {
	        return new Spec(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.description = source["description"];
	        this.kind = source["kind"];
	        this.category = source["category"];
	        this.weight = source["weight"];
	        this.enabled = source["enabled"];
	        this.params = this.convertValues(source["params"], ParamSpec);
	        this.feeds = source["feeds"];
	        this.allowed_tools = source["allowed_tools"];
	        this.reports = this.convertValues(source["reports"], ReportDecl);
	        this.subject_param = source["subject_param"];
	        this.subject_params = source["subject_params"];
	        this.subject_from = source["subject_from"];
	        this.file_param = source["file_param"];
	        this.origin = source["origin"];
	        this.overrides = source["overrides"];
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

export namespace project {
	
	export class Commit {
	    sha: string;
	    short: string;
	    subject: string;
	    author: string;
	    date: string;
	
	    static createFrom(source: any = {}) {
	        return new Commit(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.sha = source["sha"];
	        this.short = source["short"];
	        this.subject = source["subject"];
	        this.author = source["author"];
	        this.date = source["date"];
	    }
	}

}

export namespace report {
	
	export class Meta {
	    id: string;
	    project_id: string;
	    module_id: string;
	    report_id: string;
	    title: string;
	    subject?: string;
	    kind: string;
	    sha: string;
	    run_id?: string;
	    // Go type: time
	    created_at: any;
	    cost_usd: number;
	    model?: string;
	    duration_ms?: number;
	    tokens_in?: number;
	    tokens_out?: number;
	    tokens_cached?: number;
	    file: string;
	    spec_origin?: string;
	    dirty?: boolean;
	
	    static createFrom(source: any = {}) {
	        return new Meta(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.project_id = source["project_id"];
	        this.module_id = source["module_id"];
	        this.report_id = source["report_id"];
	        this.title = source["title"];
	        this.subject = source["subject"];
	        this.kind = source["kind"];
	        this.sha = source["sha"];
	        this.run_id = source["run_id"];
	        this.created_at = this.convertValues(source["created_at"], null);
	        this.cost_usd = source["cost_usd"];
	        this.model = source["model"];
	        this.duration_ms = source["duration_ms"];
	        this.tokens_in = source["tokens_in"];
	        this.tokens_out = source["tokens_out"];
	        this.tokens_cached = source["tokens_cached"];
	        this.file = source["file"];
	        this.spec_origin = source["spec_origin"];
	        this.dirty = source["dirty"];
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
	export class Review {
	    reviewed: boolean;
	    // Go type: time
	    reviewed_at: any;
	    note?: string;
	
	    static createFrom(source: any = {}) {
	        return new Review(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.reviewed = source["reviewed"];
	        this.reviewed_at = this.convertValues(source["reviewed_at"], null);
	        this.note = source["note"];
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

export namespace run {
	
	export class DryRunFeed {
	    name: string;
	    bytes: number;
	
	    static createFrom(source: any = {}) {
	        return new DryRunFeed(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.bytes = source["bytes"];
	    }
	}
	export class DryRun {
	    module_id: string;
	    title: string;
	    spec_origin?: string;
	    head_sha: string;
	    dirty: boolean;
	    agent: string;
	    model?: string;
	    tools: string[];
	    max_turns: number;
	    params: Record<string, string>;
	    refs: Record<string, string>;
	    feeds: DryRunFeed[];
	    reports: string[];
	    system_prompt: string;
	    prompt: string;
	    prompt_bytes: number;
	    elapsed_ms: number;
	
	    static createFrom(source: any = {}) {
	        return new DryRun(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.module_id = source["module_id"];
	        this.title = source["title"];
	        this.spec_origin = source["spec_origin"];
	        this.head_sha = source["head_sha"];
	        this.dirty = source["dirty"];
	        this.agent = source["agent"];
	        this.model = source["model"];
	        this.tools = source["tools"];
	        this.max_turns = source["max_turns"];
	        this.params = source["params"];
	        this.refs = source["refs"];
	        this.feeds = this.convertValues(source["feeds"], DryRunFeed);
	        this.reports = source["reports"];
	        this.system_prompt = source["system_prompt"];
	        this.prompt = source["prompt"];
	        this.prompt_bytes = source["prompt_bytes"];
	        this.elapsed_ms = source["elapsed_ms"];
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
	
	export class QATurn {
	    q: string;
	    a: string;
	
	    static createFrom(source: any = {}) {
	        return new QATurn(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.q = source["q"];
	        this.a = source["a"];
	    }
	}
	export class QueueState {
	    paused: boolean;
	    reason?: string;
	
	    static createFrom(source: any = {}) {
	        return new QueueState(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.paused = source["paused"];
	        this.reason = source["reason"];
	    }
	}
	export class RunRecord {
	    run_id: string;
	    project_id: string;
	    module_id: string;
	    agent?: string;
	    model?: string;
	    outcome: string;
	    // Go type: time
	    started_at: any;
	    // Go type: time
	    finished_at: any;
	    duration_ms?: number;
	    wall_ms?: number;
	    cost_usd?: number;
	    tokens_in?: number;
	    tokens_out?: number;
	    tokens_cached?: number;
	    reports?: string[];
	    error?: string;
	
	    static createFrom(source: any = {}) {
	        return new RunRecord(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.run_id = source["run_id"];
	        this.project_id = source["project_id"];
	        this.module_id = source["module_id"];
	        this.agent = source["agent"];
	        this.model = source["model"];
	        this.outcome = source["outcome"];
	        this.started_at = this.convertValues(source["started_at"], null);
	        this.finished_at = this.convertValues(source["finished_at"], null);
	        this.duration_ms = source["duration_ms"];
	        this.wall_ms = source["wall_ms"];
	        this.cost_usd = source["cost_usd"];
	        this.tokens_in = source["tokens_in"];
	        this.tokens_out = source["tokens_out"];
	        this.tokens_cached = source["tokens_cached"];
	        this.reports = source["reports"];
	        this.error = source["error"];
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
	export class RunHistory {
	    records: RunRecord[];
	    skipped: number;
	    partial: boolean;
	
	    static createFrom(source: any = {}) {
	        return new RunHistory(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.records = this.convertValues(source["records"], RunRecord);
	        this.skipped = source["skipped"];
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
	
	export class Status {
	    run_id: string;
	    project_id: string;
	    module_id: string;
	    agent?: string;
	    event?: agent.Event;
	    reports?: report.Meta[];
	    error?: string;
	    turns?: number;
	    turn_budget?: number;
	
	    static createFrom(source: any = {}) {
	        return new Status(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.run_id = source["run_id"];
	        this.project_id = source["project_id"];
	        this.module_id = source["module_id"];
	        this.agent = source["agent"];
	        this.event = this.convertValues(source["event"], agent.Event);
	        this.reports = this.convertValues(source["reports"], report.Meta);
	        this.error = source["error"];
	        this.turns = source["turns"];
	        this.turn_budget = source["turn_budget"];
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
	export class UsageBucket {
	    key: string;
	    label?: string;
	    attempts: number;
	    cost_usd: number;
	    tokens_in: number;
	    tokens_out: number;
	    tokens_cached: number;
	
	    static createFrom(source: any = {}) {
	        return new UsageBucket(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.key = source["key"];
	        this.label = source["label"];
	        this.attempts = source["attempts"];
	        this.cost_usd = source["cost_usd"];
	        this.tokens_in = source["tokens_in"];
	        this.tokens_out = source["tokens_out"];
	        this.tokens_cached = source["tokens_cached"];
	    }
	}
	export class UsageReport {
	    since: string;
	    entries: number;
	    skipped: number;
	    partial: boolean;
	    total: UsageBucket;
	    months: UsageBucket[];
	    modules: UsageBucket[];
	    projects: UsageBucket[];
	    kinds: UsageBucket[];
	    models: UsageBucket[];
	
	    static createFrom(source: any = {}) {
	        return new UsageReport(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.since = source["since"];
	        this.entries = source["entries"];
	        this.skipped = source["skipped"];
	        this.partial = source["partial"];
	        this.total = this.convertValues(source["total"], UsageBucket);
	        this.months = this.convertValues(source["months"], UsageBucket);
	        this.modules = this.convertValues(source["modules"], UsageBucket);
	        this.projects = this.convertValues(source["projects"], UsageBucket);
	        this.kinds = this.convertValues(source["kinds"], UsageBucket);
	        this.models = this.convertValues(source["models"], UsageBucket);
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

