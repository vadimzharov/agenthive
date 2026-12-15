export function filterPickerItems(items, query, category, getSearchText, getCategory) {
  const q = query.trim().toLowerCase();
  return items.filter((item) => {
    const searchMatch = !q || getSearchText(item).toLowerCase().includes(q);
    const itemCategory = getCategory(item);
    const categoryMatch = category === "All" || (category === "Mine" && !item.shared) || (category === "Shared" && item.shared) || itemCategory === category;
    return searchMatch && categoryMatch;
  });
}

export function selectedPickerNames(items, selected, getId, getName) {
  return items.filter((item) => selected.includes(getId(item))).map(getName);
}

export function canSelectPickerItem(selected, id, limit) {
  return selected.includes(id) || limit == null || selected.length < limit;
}
