package app

const tables = `
CREATE TABLE IF NOT EXISTS boardclock(id INTEGER PRIMARY KEY CHECK(id=1), n INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS boards(workspace_id INTEGER PRIMARY KEY, tz TEXT NOT NULL DEFAULT 'UTC', currency TEXT NOT NULL DEFAULT 'USD');
CREATE TABLE IF NOT EXISTS prefs(user_id INTEGER PRIMARY KEY, mail INTEGER NOT NULL DEFAULT 0);
CREATE TABLE IF NOT EXISTS projects(id INTEGER PRIMARY KEY AUTOINCREMENT, workspace_id INTEGER NOT NULL, key TEXT NOT NULL, name TEXT NOT NULL, about TEXT NOT NULL DEFAULT '', private INTEGER NOT NULL DEFAULT 0, closed INTEGER NOT NULL DEFAULT 0, lead_id INTEGER NOT NULL DEFAULT 0, seq INTEGER NOT NULL DEFAULT 0, created_at INTEGER NOT NULL, UNIQUE(workspace_id,key));
CREATE TABLE IF NOT EXISTS project_people(project_id INTEGER NOT NULL, user_id INTEGER NOT NULL, may TEXT NOT NULL DEFAULT 'write', PRIMARY KEY(project_id,user_id));
CREATE TABLE IF NOT EXISTS agents(id INTEGER PRIMARY KEY AUTOINCREMENT, workspace_id INTEGER NOT NULL, name TEXT NOT NULL, fold TEXT NOT NULL, about TEXT NOT NULL DEFAULT '', keeper_id INTEGER NOT NULL, hours TEXT NOT NULL DEFAULT '', at_once INTEGER NOT NULL DEFAULT 1, budget INTEGER NOT NULL DEFAULT 0, may_pick INTEGER NOT NULL DEFAULT 1, may_check INTEGER NOT NULL DEFAULT 0, may_open INTEGER NOT NULL DEFAULT 0, may_hand INTEGER NOT NULL DEFAULT 1, state TEXT NOT NULL DEFAULT 'active', why TEXT NOT NULL DEFAULT '', seen_at INTEGER NOT NULL DEFAULT 0, created_at INTEGER NOT NULL);
CREATE UNIQUE INDEX IF NOT EXISTS ux_agent_name ON agents(workspace_id,fold) WHERE state<>'removed';
CREATE TABLE IF NOT EXISTS agent_keys(id INTEGER PRIMARY KEY AUTOINCREMENT, agent_id INTEGER NOT NULL, label TEXT NOT NULL, hash TEXT NOT NULL UNIQUE, tail TEXT NOT NULL, created_by INTEGER NOT NULL, created_at INTEGER NOT NULL, used_at INTEGER NOT NULL DEFAULT 0);
CREATE TABLE IF NOT EXISTS agent_projects(agent_id INTEGER NOT NULL, project_id INTEGER NOT NULL, PRIMARY KEY(agent_id,project_id));
CREATE TABLE IF NOT EXISTS agent_kinds(agent_id INTEGER NOT NULL, kind_id INTEGER NOT NULL, PRIMARY KEY(agent_id,kind_id));
CREATE TABLE IF NOT EXISTS issues(id INTEGER PRIMARY KEY AUTOINCREMENT, workspace_id INTEGER NOT NULL, project_id INTEGER NOT NULL, num INTEGER NOT NULL, title TEXT NOT NULL, body TEXT NOT NULL DEFAULT '', fold TEXT NOT NULL DEFAULT '', kind_id INTEGER NOT NULL DEFAULT 0, state TEXT NOT NULL DEFAULT 'backlog', priority INTEGER NOT NULL DEFAULT 3, user_id INTEGER NOT NULL DEFAULT 0, agent_id INTEGER NOT NULL DEFAULT 0, why TEXT NOT NULL DEFAULT '', parent_id INTEGER NOT NULL DEFAULT 0, cycle_id INTEGER NOT NULL DEFAULT 0, rank REAL NOT NULL DEFAULT 0, version INTEGER NOT NULL DEFAULT 1, by_user INTEGER NOT NULL DEFAULT 0, by_agent INTEGER NOT NULL DEFAULT 0, created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL, started_at INTEGER NOT NULL DEFAULT 0, closed_at INTEGER NOT NULL DEFAULT 0, UNIQUE(project_id,num));
CREATE INDEX IF NOT EXISTS ix_issues_board ON issues(workspace_id,state,rank);
CREATE INDEX IF NOT EXISTS ix_issues_project ON issues(project_id,state,rank);
CREATE INDEX IF NOT EXISTS ix_issues_new ON issues(workspace_id,updated_at);
CREATE INDEX IF NOT EXISTS ix_issues_parent ON issues(parent_id) WHERE parent_id>0;
CREATE INDEX IF NOT EXISTS ix_issues_agent ON issues(agent_id,state) WHERE agent_id>0;
CREATE INDEX IF NOT EXISTS ix_issues_user ON issues(user_id,state) WHERE user_id>0;
CREATE INDEX IF NOT EXISTS ix_issues_closed ON issues(workspace_id,closed_at) WHERE closed_at>0;
CREATE INDEX IF NOT EXISTS ix_issues_cycle ON issues(cycle_id) WHERE cycle_id>0;
CREATE TABLE IF NOT EXISTS old_keys(workspace_id INTEGER NOT NULL, key TEXT NOT NULL, issue_id INTEGER NOT NULL, PRIMARY KEY(workspace_id,key));
CREATE TABLE IF NOT EXISTS issue_labels(issue_id INTEGER NOT NULL, label_id INTEGER NOT NULL, PRIMARY KEY(issue_id,label_id));
CREATE INDEX IF NOT EXISTS ix_issue_labels ON issue_labels(label_id);
CREATE TABLE IF NOT EXISTS waits(issue_id INTEGER NOT NULL, for_id INTEGER NOT NULL, PRIMARY KEY(issue_id,for_id));
CREATE INDEX IF NOT EXISTS ix_waits_for ON waits(for_id);
CREATE TABLE IF NOT EXISTS comments(id INTEGER PRIMARY KEY AUTOINCREMENT, workspace_id INTEGER NOT NULL, issue_id INTEGER NOT NULL, user_id INTEGER NOT NULL DEFAULT 0, agent_id INTEGER NOT NULL DEFAULT 0, what TEXT NOT NULL DEFAULT '', text TEXT NOT NULL, fold TEXT NOT NULL, created_at INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS ix_comments ON comments(issue_id,id);
CREATE TABLE IF NOT EXISTS history(id INTEGER PRIMARY KEY AUTOINCREMENT, workspace_id INTEGER NOT NULL, issue_id INTEGER NOT NULL, user_id INTEGER NOT NULL DEFAULT 0, agent_id INTEGER NOT NULL DEFAULT 0, what TEXT NOT NULL, text TEXT NOT NULL DEFAULT '', created_at INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS ix_history ON history(issue_id,id);
CREATE INDEX IF NOT EXISTS ix_history_at ON history(workspace_id,created_at);
CREATE TABLE IF NOT EXISTS stints(id INTEGER PRIMARY KEY AUTOINCREMENT, workspace_id INTEGER NOT NULL, issue_id INTEGER NOT NULL, user_id INTEGER NOT NULL DEFAULT 0, agent_id INTEGER NOT NULL DEFAULT 0, keeper_id INTEGER NOT NULL DEFAULT 0, job TEXT NOT NULL, started_at INTEGER NOT NULL, tick INTEGER NOT NULL, lease INTEGER NOT NULL DEFAULT 0, open INTEGER NOT NULL DEFAULT 1, ended_at INTEGER NOT NULL DEFAULT 0, secs INTEGER NOT NULL DEFAULT 0, how TEXT NOT NULL DEFAULT '');
CREATE UNIQUE INDEX IF NOT EXISTS ux_stints_open ON stints(issue_id) WHERE open=1;
CREATE INDEX IF NOT EXISTS ix_stints_lease ON stints(open,lease);
CREATE INDEX IF NOT EXISTS ix_stints_issue ON stints(issue_id,id);
CREATE INDEX IF NOT EXISTS ix_stints_at ON stints(workspace_id,ended_at);
CREATE INDEX IF NOT EXISTS ix_stints_agent ON stints(agent_id,open);
CREATE TABLE IF NOT EXISTS passed_on(issue_id INTEGER NOT NULL, agent_id INTEGER NOT NULL, PRIMARY KEY(issue_id,agent_id));
CREATE TABLE IF NOT EXISTS asks(id INTEGER PRIMARY KEY AUTOINCREMENT, workspace_id INTEGER NOT NULL, issue_id INTEGER NOT NULL, user_id INTEGER NOT NULL DEFAULT 0, agent_id INTEGER NOT NULL DEFAULT 0, to_user INTEGER NOT NULL DEFAULT 0, what TEXT NOT NULL, text TEXT NOT NULL, created_at INTEGER NOT NULL, answered_at INTEGER NOT NULL DEFAULT 0, answer TEXT NOT NULL DEFAULT '', answer_by INTEGER NOT NULL DEFAULT 0);
CREATE INDEX IF NOT EXISTS ix_asks ON asks(issue_id,answered_at);
CREATE INDEX IF NOT EXISTS ix_asks_open ON asks(answered_at,to_user);
CREATE TABLE IF NOT EXISTS deliveries(id INTEGER PRIMARY KEY AUTOINCREMENT, workspace_id INTEGER NOT NULL, issue_id INTEGER NOT NULL, n INTEGER NOT NULL, user_id INTEGER NOT NULL DEFAULT 0, agent_id INTEGER NOT NULL DEFAULT 0, text TEXT NOT NULL, items TEXT NOT NULL, state TEXT NOT NULL DEFAULT 'waiting', checker_user INTEGER NOT NULL DEFAULT 0, checker_agent INTEGER NOT NULL DEFAULT 0, note TEXT NOT NULL DEFAULT '', correction TEXT NOT NULL DEFAULT '', fold TEXT NOT NULL DEFAULT '', created_at INTEGER NOT NULL, checked_at INTEGER NOT NULL DEFAULT 0, UNIQUE(issue_id,n));
CREATE INDEX IF NOT EXISTS ix_deliveries ON deliveries(workspace_id,fold) WHERE fold<>'';
CREATE TABLE IF NOT EXISTS inbox(id INTEGER PRIMARY KEY AUTOINCREMENT, workspace_id INTEGER NOT NULL, user_id INTEGER NOT NULL, issue_id INTEGER NOT NULL DEFAULT 0, skill_id INTEGER NOT NULL DEFAULT 0, agent_id INTEGER NOT NULL DEFAULT 0, what TEXT NOT NULL, text TEXT NOT NULL, created_at INTEGER NOT NULL, done_at INTEGER NOT NULL DEFAULT 0);
CREATE INDEX IF NOT EXISTS ix_inbox ON inbox(user_id,done_at,id);
CREATE INDEX IF NOT EXISTS ix_inbox_issue ON inbox(issue_id);
CREATE TABLE IF NOT EXISTS costs(id INTEGER PRIMARY KEY AUTOINCREMENT, workspace_id INTEGER NOT NULL, agent_id INTEGER NOT NULL, issue_id INTEGER NOT NULL, amount INTEGER NOT NULL CHECK(amount>0), what TEXT NOT NULL, month TEXT NOT NULL, created_at INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS ix_costs ON costs(agent_id,month);
CREATE INDEX IF NOT EXISTS ix_costs_issue ON costs(issue_id);
CREATE INDEX IF NOT EXISTS ix_costs_at ON costs(workspace_id,created_at);
CREATE TABLE IF NOT EXISTS skills(id INTEGER PRIMARY KEY AUTOINCREMENT, workspace_id INTEGER NOT NULL, title TEXT NOT NULL, project_id INTEGER NOT NULL DEFAULT 0, kind_id INTEGER NOT NULL DEFAULT 0, live INTEGER NOT NULL DEFAULT 0, off INTEGER NOT NULL DEFAULT 0, fold TEXT NOT NULL DEFAULT '', created_at INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS ix_skills ON skills(workspace_id);
CREATE TABLE IF NOT EXISTS skill_versions(id INTEGER PRIMARY KEY AUTOINCREMENT, skill_id INTEGER NOT NULL, n INTEGER NOT NULL, text TEXT NOT NULL, why TEXT NOT NULL DEFAULT '', state TEXT NOT NULL DEFAULT 'waiting', user_id INTEGER NOT NULL DEFAULT 0, agent_id INTEGER NOT NULL DEFAULT 0, judge_id INTEGER NOT NULL DEFAULT 0, note TEXT NOT NULL DEFAULT '', created_at INTEGER NOT NULL, judged_at INTEGER NOT NULL DEFAULT 0, UNIQUE(skill_id,n));
CREATE TABLE IF NOT EXISTS skill_issues(skill_id INTEGER NOT NULL, issue_id INTEGER NOT NULL, delivery_id INTEGER NOT NULL DEFAULT 0, n INTEGER NOT NULL DEFAULT 0, what TEXT NOT NULL, created_at INTEGER NOT NULL, PRIMARY KEY(skill_id,issue_id,delivery_id,what));
CREATE TABLE IF NOT EXISTS views(id INTEGER PRIMARY KEY AUTOINCREMENT, workspace_id INTEGER NOT NULL, user_id INTEGER NOT NULL, name TEXT NOT NULL, page TEXT NOT NULL, query TEXT NOT NULL, shared INTEGER NOT NULL DEFAULT 0);
CREATE INDEX IF NOT EXISTS ix_views ON views(workspace_id);
CREATE TABLE IF NOT EXISTS replies(agent_id INTEGER NOT NULL, ref TEXT NOT NULL, hash TEXT NOT NULL, body TEXT NOT NULL, created_at INTEGER NOT NULL, PRIMARY KEY(agent_id,ref));
CREATE TABLE IF NOT EXISTS imports(workspace_id INTEGER NOT NULL, ref TEXT NOT NULL, n INTEGER NOT NULL, created_at INTEGER NOT NULL, PRIMARY KEY(workspace_id,ref));
`

// triggers clean up behind the shared pages of the frame, which delete records with one statement.
const triggers = `
CREATE TRIGGER IF NOT EXISTS person_gone AFTER DELETE ON members BEGIN
 UPDATE issues SET user_id=0, why='The person it was assigned to has left.', state=CASE WHEN state='doing' THEN 'ready' ELSE state END, version=version+1 WHERE workspace_id=old.workspace_id AND user_id=old.user_id AND state NOT IN ('done','dropped');
 UPDATE stints SET open=0, how='left', ended_at=MAX(started_at,CAST(strftime('%s','now') AS INTEGER)), secs=MAX(0,CAST(strftime('%s','now') AS INTEGER)-started_at) WHERE workspace_id=old.workspace_id AND user_id=old.user_id AND open=1;
 UPDATE asks SET to_user=0 WHERE workspace_id=old.workspace_id AND to_user=old.user_id AND answered_at=0;
 UPDATE agents SET state='paused', why='The person who answered for it has left.' WHERE workspace_id=old.workspace_id AND keeper_id=old.user_id AND state<>'removed';
 UPDATE projects SET lead_id=0 WHERE workspace_id=old.workspace_id AND lead_id=old.user_id;
 DELETE FROM project_people WHERE user_id=old.user_id AND project_id IN (SELECT id FROM projects WHERE workspace_id=old.workspace_id);
 DELETE FROM inbox WHERE workspace_id=old.workspace_id AND user_id=old.user_id;
 DELETE FROM views WHERE workspace_id=old.workspace_id AND user_id=old.user_id;
END;
CREATE TRIGGER IF NOT EXISTS person_reads AFTER UPDATE OF role ON members WHEN new.role='viewer' AND old.role<>'viewer' BEGIN
 UPDATE issues SET user_id=0, why='The person it was assigned to may only read now.', state=CASE WHEN state='doing' THEN 'ready' ELSE state END, version=version+1 WHERE workspace_id=old.workspace_id AND user_id=old.user_id AND state NOT IN ('done','dropped');
 UPDATE stints SET open=0, how='left', ended_at=MAX(started_at,CAST(strftime('%s','now') AS INTEGER)), secs=MAX(0,CAST(strftime('%s','now') AS INTEGER)-started_at) WHERE workspace_id=old.workspace_id AND user_id=old.user_id AND open=1;
 UPDATE asks SET to_user=0 WHERE workspace_id=old.workspace_id AND to_user=old.user_id AND answered_at=0;
 UPDATE agents SET state='paused', why='The person who answered for it may only read now.' WHERE workspace_id=old.workspace_id AND keeper_id=old.user_id AND state<>'removed';
END;
CREATE TRIGGER IF NOT EXISTS label_gone AFTER DELETE ON labels BEGIN DELETE FROM issue_labels WHERE label_id=old.id; UPDATE rules SET active=0 WHERE label=old.id; END;
CREATE TRIGGER IF NOT EXISTS cycle_gone AFTER DELETE ON cycles BEGIN UPDATE issues SET cycle_id=0, version=version+1 WHERE cycle_id=old.id; END;
CREATE TRIGGER IF NOT EXISTS kind_used BEFORE DELETE ON kinds WHEN EXISTS(SELECT 1 FROM issues WHERE kind_id=old.id) BEGIN SELECT RAISE(ABORT,'keep: There are issues of this kind. Give them another kind first, or rename this one.'); END;
CREATE TRIGGER IF NOT EXISTS kind_gone AFTER DELETE ON kinds BEGIN DELETE FROM agent_kinds WHERE kind_id=old.id; UPDATE rules SET active=0 WHERE kind=old.id; UPDATE skills SET off=1 WHERE kind_id=old.id; END;
`
