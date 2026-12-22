// el builds an element. Strings become text nodes. There is no innerHTML anywhere
// in the panel, so page data cannot inject markup.
export function el(tag, attrs, ...children) {
  const node = document.createElement(tag);
  if (attrs) {
    for (const [name, value] of Object.entries(attrs)) {
      if (value === undefined || value === null || value === false) continue;
      if (name === "class") node.className = String(value);
      else if (name === "text") node.textContent = String(value);
      else if (name.startsWith("on") && typeof value === "function") {
        node.addEventListener(name.slice(2), value);
      } else if (name === "style") {
        for (const [prop, v] of Object.entries(value)) node.style.setProperty(prop, String(v));
      } else node.setAttribute(name, value === true ? "" : String(value));
    }
  }
  for (const c of children.flat()) {
    if (c === undefined || c === null || c === false) continue;
    node.append(c instanceof Node ? c : document.createTextNode(String(c)));
  }
  return node;
}

// replaceChildren clears a container and fills it with nodes.
export function fill(container, nodes) {
  container.replaceChildren(...nodes);
  return container;
}
