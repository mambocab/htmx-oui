package textjs

// Which leaf each genui component uses
//
// Every place in @openuidev/react-ui 0.20.3's genui libraries (openuiLibrary, openuiChatLibrary)
// that renders markdown, inline markdown, highlighted code or math goes through one of the leaves
// below. The Go renderer emits the surrounding structure and calls RenderLeaf(Env) for the
// fragment. Env.Sources: inside a chat-library Card with `sources`, pass them for every leaf in
// that card (inline [n] citations resolve against them in TextContentWrapper, InlineMarkdownRenderer
// and the leaves built on it; without sources a citation renders nothing, as upstream).
//
//	genui component            leaf (props)
//	-------------------------  --------------------------------------------------------------------
//	TextContent(text, size)    <div> or, for size != "default", <div style="--openui-text-body-default:
//	                           var(--openui-text-body-<sm|lg|sm-heavy|lg-heavy>);--openui-text-body-
//	                           default-letter-spacing:var(<same>-letter-spacing)"> around
//	                           TextContentWrapper {textMarkdown: text}  (GFM without single ~,
//	                           $$math$$ via KaTeX, remark-breaks, [n] citations)
//	MarkDownRenderer(t, v)     MarkDownRenderer {textMarkdown: t, variant: v}  (plain react-markdown:
//	                           no GFM tables/strikethrough/task lists, no math, no citations)
//	CodeBlock(lang, code)      CodeBlock {language: lang, codeString: code}  (no theme → vscDarkPlus
//	                           inline styles; fenced code inside MarkDownRenderer uses oneLight)
//	Callout(v, title, desc)    Callout chrome around MarkDownRenderer {textMarkdown: desc}
//	Steps / StepsItem          per item with string details: MarkDownRenderer {textMarkdown: details}
//	InlineHeader(h, d)         InlineHeader {heading: h, description: d}
//	Text(value, subtext,...)   TextBlockView {variant: subtext ? "text-subtext" : "text",
//	                           primary: value, secondary: subtext, type: variant, size, align: "left",
//	                           secondaryTone: "positive"/"negative" when subtextVariant == "metric"
//	                           and subtext starts with "+"/"-"}
//	BoldText(...)              TextBlockView {variant: subtext ? "highlight-text-number-subtext" :
//	                           variant == "number" ? "highlight-number" : "highlight-text", rest as Text}
//	IconText(..)               TextBlockView {variant: bold ? "highlight-text-number-subtext" :
//	                           "text-subtext", primary: title, secondary: subtitle, type: "text",
//	                           size: layout == "horizontal" ? "xs" : "sm", align: "left"}
//	ImageText(..)              same TextBlockView props as IconText
//	ImageTextLarge(..)         TextBlockView {variant: "highlight-text", primary: title,
//	                           secondary: subtitle, type: "text", size: "sm", align: "left"}
//	EntityList rows            per cell: InlineMarkdownRenderer {content: left} / {content: right}
//	OptionCards items          InlineMarkdownRenderer {content: title}, {content: subtitle}
//	ContextCardBlock items     InlineMarkdownRenderer {content: body} (string titles are plain text)
//
// Containers (Card, Tabs, Accordion, Carousel, SectionBlock, Modal, Form, FormControl, the other
// card blocks) only reach markdown through the children above.
//
// TextBlockView and InlineHeader contain no text processing beyond InlineMarkdownRenderer; they are
// exposed so callers can take whole fragments from upstream instead of reproducing them.
//
// Fidelity notes (checked by reference/scripts/check-textjs.mjs against upstream rendered
// client-side in Chromium, light mode):
//   - Output equals upstream's settled client DOM: after TextContentWrapper's effect has loaded
//     rehype-katex and IconWrapper's effect has loaded Citation's globe icon (the bundle starts in
//     that state). React's server renderer prints a few attributes in a different order than the
//     client sets them (<img> src, <input> type, style vs node); the DOM is otherwise identical.
//   - Upstream really emits node="[object Object]" on react-markdown's code/a/table elements
//     (its components spread react-markdown's `node` prop onto the DOM); so does this output.
//   - Raw HTML in markdown is escaped (react-markdown without rehype-raw); emoji shortcodes such as
//     :smile: stay literal (no emoji plugin upstream); javascript:/data: link targets become
//     href=""; $x$ is text and $$x$$ is math (singleDollarTextMath: false), TextContent only.
//   - Inline styles are React's server serialization (color:#d4d4d4;...); the browser's own
//     serialization of the same styles differs only in formatting.
