// Keep the template list's permission decisions independent from its markup.
export function templateActions(template, user) {
  const isAdmin = user?.role === "admin";
  const subject = user?.subject || "";
  const own = template.owner === subject || (user?.mode === "none" && template.owner === "none:");
  const canEdit = own || (isAdmin && template.shared);
  return {
    // TODO(#870): expose Use once template deployment is available.
    use: false,
    edit: canEdit,
    duplicate: true,
    share: isAdmin && (own || template.shared),
    delete: canEdit,
  };
}
