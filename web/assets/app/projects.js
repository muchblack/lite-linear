export function projectLabel(project) {
  return `${project.name_zh ?? project.name}（${project.key}）`;
}

export function projectBody({ key, name, nameZh = '' }) {
  const body = { key, name };
  if (nameZh.trim()) body.name_zh = nameZh.trim();
  return body;
}

export function projectNameZhBody(input) {
  return { name_zh: input.trim() || null };
}

export function projectNameZhChanged(input, current) {
  return projectNameZhBody(input).name_zh !== (current ?? null);
}

export function projectEditBody({ key, name, nameZh, public: isPublic }, current) {
  const body = {};
  if (key.trim().toUpperCase() !== current.key) body.key = key.trim().toUpperCase();
  if (name.trim() !== current.name) body.name = name.trim();
  if (projectNameZhChanged(nameZh, current.name_zh)) Object.assign(body, projectNameZhBody(nameZh));
  if (isPublic !== current.public) body.public = isPublic;
  return body;
}

export function projectEditChanged(fields, current) {
  return Object.keys(projectEditBody(fields, current)).length > 0;
}

export function replaceProject(projects, updated) {
  return projects.map(project => project.id === updated.id ? updated : project);
}

export function projectKeyError(error) {
  return error?.status === 409 && error?.code === 'KEY_EXISTS';
}
