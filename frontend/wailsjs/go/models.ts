export namespace main {
	
	export class RecentProject {
	    dir: string;
	    name: string;
	    updatedAt: number;
	
	    static createFrom(source: any = {}) {
	        return new RecentProject(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.dir = source["dir"];
	        this.name = source["name"];
	        this.updatedAt = source["updatedAt"];
	    }
	}
	export class TemplateInfo {
	    id: string;
	    yaml: string;
	
	    static createFrom(source: any = {}) {
	        return new TemplateInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.yaml = source["yaml"];
	    }
	}

}

