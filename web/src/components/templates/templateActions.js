// Keep the template list's permission decisions independent from its markup.
export function templateActions(template, user) {
  const isAdmin = user?.role === "admin";
  const subject = user?.subject || "";
  const own = template.owner === subject || (user?.mode === "none" && template.owner === "none:");
  const canEdit = template.builtIn ? isAdmin : own || (isAdmin && template.shared);
  return {
    use: template.hidden !== true,
    edit: canEdit,
    duplicate: true,
    share: !template.builtIn && isAdmin && (own || template.shared),
    delete: !template.builtIn && canEdit,
    reset: template.builtIn === true && isAdmin && (template.edited === true || template.newerBuiltInAvailable === true),
    hide: template.builtIn === true && isAdmin && !template.hidden,
    show: template.builtIn === true && isAdmin && template.hidden === true,
  };
}
