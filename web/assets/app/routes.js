export function parseRoute(path) {
  if (path === '/') return { type: 'home' };
  if (path === '/login') return { type: 'login' };
  const documents = /^\/w\/([^/]+)\/projects\/([^/]+)\/documents$/.exec(path);
  const document = /^\/w\/([^/]+)\/documents\/([^/]+)$/.exec(path);
  if (documents || document) {
    try {
      if (documents) return { type: 'workspace', workspace: decodeURIComponent(documents[1]), project: decodeURIComponent(documents[2]), tab: 'documents' };
      return { type: 'workspace', workspace: decodeURIComponent(document[1]), project: '', document: decodeURIComponent(document[2]) };
    } catch { return { type: 'not-found' }; }
  }
  const issue = /^\/w\/([^/]+)\/issues\/([^/]+)$/.exec(path);
  if (issue) {
    try {
      return { type: 'issue', workspace: decodeURIComponent(issue[1]), ref: decodeURIComponent(issue[2]) };
    } catch { return { type: 'not-found' }; }
  }
  const match = /^\/w\/([^/]+)(?:\/projects\/([^/]+))?$/.exec(path);
  if (match) {
    try {
      return {
        type: 'workspace',
        workspace: decodeURIComponent(match[1]),
        project: match[2] ? decodeURIComponent(match[2]) : ''
      };
    } catch {}
  }
  return { type: 'not-found' };
}
export function issuePath(workspace, ref) {
  return workspacePath(workspace) + '/issues/' + encodeURIComponent(ref);
}
export function workspacePath(workspace, project = '') {
  return '/w/' + encodeURIComponent(workspace) +
    (project ? '/projects/' + encodeURIComponent(project) : '');
}
export function chooseWorkspace(workspaces, stored) {
  return workspaces.find(w => w.key === stored) ?? workspaces[0] ?? null;
}

export function readOnlyRedirect(readOnly, route, workspaces, projects) {
  return !!(readOnly && route.workspace &&
    (!workspaces.some(w => w.key === route.workspace) ||
      route.project && projects && !projects.some(p => p.key === route.project)));
}
