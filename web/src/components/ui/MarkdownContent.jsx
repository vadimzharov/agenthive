import { renderMarkdownContent } from "./markdownContent.js";

export function MarkdownContent({ children, className = "" }) {
  return renderMarkdownContent(children, className);
}
