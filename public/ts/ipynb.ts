import '@jupyterlab/rendermime/style/base.css';
import { MimeModel, RenderMimeRegistry, standardRendererFactories, svgRendererFactory } from '@jupyterlab/rendermime';
import { Widget } from '@lumino/widgets';
import hljs from 'highlight.js/lib/common';
import { Marked } from 'marked';
import { newTypesetter } from './mathjax';
import { isBlank, Sanitizer } from './sanitizer';

// JupyterLab's renderer draws the Markdown cells and the outputs of a notebook.
// This file reads the notebook, colours its code and hands over the rest.

// nbformat stores text either as a string or as a list of lines.
const join = (text: any): string => (Array.isArray(text) ? text.join('') : String(text ?? ''));

const highlight = (code: string, language = ''): string =>
  hljs.highlight(code, { language: hljs.getLanguage(language) ? language : 'plaintext' }).value;

const marked = new Marked({
  renderer: {
    code: ({ text, lang }) => `<pre><code>${highlight(text, lang)}</code></pre>\n`,
    // MathJax would pair an escaped dollar sign with the next one, unless a tag
    // sets it apart.
    text: (token) => (token.type === 'escape' && token.text === '$' ? '<span>$</span>' : false),
  },
});

// JupyterLab pairs a dollar sign with the next one, even on another line. That turns
// a list or a table of prices into a formula, so hide the dollar signs from it that
// aren't part of one of these.
const NO_PRICES = [
  /(`+)[^]*?\1/, // code
  /\\[^]/, // an escaped character
  /\$\$[^]*?\$\$/,
  /\$(?!\d[^$\n]*\$\d)(?:\\.|[^$\\\n])+\$/, // a formula on one line, but not $5 or $10
  /\$(?=[^$]*(?:[\\^]|(?<![A-Za-z]{2})_))(?:\\[^]|(?!\n\s*\n)[^$\\])+\$(?!\w)/, // or on several, with LaTeX in it
];
const PRICES = new RegExp(`${NO_PRICES.map((part) => part.source).join('|')}|(?<!\\$)(\\$)(?!\\$)`, 'g');
const hidePrices = (markdown: string): string => markdown.replace(PRICES, (all, _, price) => (price ? '\uE000' : all));
// Show them again, set apart like an escaped one, unless they are part of a tag, such
// as in the address of a link.
const showPrices = (html: string): string =>
  html.replace(/<[^<>]*>|\uE000/g, (tag) =>
    tag === '\uE000' ? '<span>$</span>' : tag.replace(/\uE000|%EE%80%80/g, '$')
  );

const rendermime = new RenderMimeRegistry({
  initialFactories: standardRendererFactories,
  markdownParser: { render: async (source) => showPrices(marked.parse(source) as string) },
  sanitizer: new Sanitizer(),
});
// JupyterLab keeps SVG for notebooks the user trusts. It draws it as an <img>,
// where scripts don't run, so show it here as well.
rendermime.addFactory({ ...svgRendererFactory, safe: true });

// nbformat 3 names the formats of an output differently.
const oldTypes: Record<string, string> = {
  text: 'text/plain',
  html: 'text/html',
  latex: 'text/latex',
  svg: 'image/svg+xml',
  png: 'image/png',
  jpeg: 'image/jpeg',
};

// The formats an output is available in, by MIME type.
function outputData(output: any): Record<string, string> {
  if (output.output_type === 'stream') {
    const name = (output.name ?? output.stream) === 'stderr' ? 'stderr' : 'stdout';
    return { [`application/vnd.jupyter.${name}`]: join(output.text) };
  }
  // pyerr is nbformat 3.
  if (['error', 'pyerr'].includes(output.output_type)) {
    const traceback = [output.traceback ?? []].flat().join('\n');
    const summary = ['Error', output.ename, output.evalue].filter(Boolean).join(': ');
    return { 'application/vnd.jupyter.stderr': traceback || summary };
  }
  const data = Object.fromEntries(
    Object.entries(output.data ?? output).map(([type, value]) => [oldTypes[type] ?? type, join(value)])
  );
  // JupyterLab prefers HTML, then Markdown and LaTeX. When nothing is left of the
  // HTML, show the picture or the text that comes with a video or a chart, or with
  // an empty result of R such as character(0).
  if ('text/html' in data && isBlank(data['text/html'])) {
    for (const type of ['text/html', 'text/markdown', 'text/latex']) delete data[type];
  }
  return data;
}

function append(parent: HTMLElement, className: string, tag = 'div'): HTMLElement {
  const el = document.createElement(tag);
  el.className = className;
  return parent.appendChild(el);
}

async function drawCell(container: HTMLElement, cell: any, language: string, registry: RenderMimeRegistry) {
  // In [1]: for a code cell and Out[1]: for its result, or In [ ]: if it never
  // ran. nbformat 3 calls the number prompt_number.
  const prompt = (name: string) => `${name}[${cell.execution_count ?? cell.prompt_number ?? ' '}]:`;

  // Draw the best of the given formats.
  const draw = async (className: string, data: Record<string, string>, metadata = {}, label = '') => {
    const mimeType = registry.preferredMimeType(data);
    if (!mimeType) return;
    if (mimeType === 'text/markdown') data[mimeType] = hidePrices(data[mimeType]);
    if (label) append(container, 'jupyter-prompt').textContent = label;
    const renderer = registry.createRenderer(mimeType);
    const { node } = renderer;
    node.classList.add(...className.split(' '));
    // Give it the look of Markdown files.
    node.classList.replace('jp-RenderedHTMLCommon', 'markdown-body');
    Widget.attach(renderer, container);
    // JupyterLab sanitizes what isn't trusted. Never trust HTML or Markdown.
    await renderer.renderModel(new MimeModel({ data, metadata, trusted: mimeType === 'image/svg+xml' }));

    // JupyterLab opens links in a new tab. Those to a heading stay on the page.
    node.querySelectorAll('a[href^="#"]').forEach((link) => link.setAttribute('target', '_self'));
    node.querySelectorAll<HTMLElement>('[data-jupyter-id]').forEach((heading) => (heading.id ||= heading.dataset.jupyterId!));
    // The images pasted into a Markdown cell are stored in the cell.
    node.querySelectorAll<HTMLImageElement>('img[src^="attachment:"]').forEach((img) => {
      const name = img.getAttribute('src')!.slice('attachment:'.length);
      const [image] = Object.entries(cell.attachments?.[name] ?? cell.attachments?.[decodeURIComponent(name)] ?? {});
      if (image) img.src = `data:${image[0]};base64,${join(image[1])}`;
    });
  };

  const drawing: Promise<void>[] = [];
  const source = join(cell.source ?? cell.input);
  if (cell.cell_type === 'markdown') {
    drawing.push(draw('jupyter-cell markdown-cell', { 'text/markdown': source }));
  } else if (cell.cell_type === 'heading') {
    drawing.push(draw('jupyter-cell markdown-cell', { 'text/markdown': `${'#'.repeat(cell.level)} ${source}` }));
  } else {
    if (cell.cell_type === 'code') append(container, 'jupyter-prompt').textContent = prompt('In ');
    const pre = append(append(container, `jupyter-cell ${cell.cell_type}-cell`), 'hljs', 'pre');
    append(pre, 'hljs', 'code').innerHTML = highlight(source, cell.cell_type === 'code' ? language : '');
  }

  for (const output of cell.outputs ?? []) {
    // What the cell printed or plotted has no number. nbformat 3 calls the result pyout.
    const isResult = ['execute_result', 'pyout'].includes(output.output_type);
    drawing.push(draw('jupyter-output', outputData(output), output.metadata, isResult ? prompt('Out') : ''));
  }
  await Promise.all(drawing);
}

function showSource(el: HTMLElement, source: string, error: unknown) {
  console.error('Could not read this part of the notebook, showing its source:', error);
  el.replaceChildren();
  append(el, 'jupyter-cell', 'pre').textContent = source;
}

async function drawNotebook(notebook: HTMLElement) {
  // The text the copy button uses, so that the page only holds it once.
  const source = notebook.closest('article')!.querySelector('textarea')!.value;

  // Drawing a large notebook blocks the page. Wait for two frames, for the
  // browser to paint the spinner of the template first.
  await new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve)));

  try {
    const { cells, worksheets, metadata } = JSON.parse(source);
    // Trust the kernel first: .NET notebooks can have "python" in language_info. Those
    // of Spark leave it empty, with a name there that highlight.js doesn't know.
    const kernel = join(metadata?.kernelspec?.language);
    const name = join(metadata?.language_info?.name);
    const isKnown = (language: string) => !!hljs.getLanguage(language);
    const [math] = await Promise.allSettled([
      newTypesetter(),
      // The common languages don't include Julia, Scala or MATLAB.
      isKnown(kernel || name || 'python') || import('highlight.js'),
    ]);
    if (!notebook.isConnected) return;
    const language = [kernel, name].find(isKnown) ?? (kernel || 'python');

    const registry = rendermime.clone({ latexTypesetter: math.status === 'fulfilled' ? math.value : undefined });
    notebook.replaceChildren();
    // nbformat 3 keeps the cells in worksheets.
    for (const cell of cells ?? worksheets.flatMap((sheet: any) => sheet.cells)) {
      const container = append(notebook, 'jupyter-cell-container');
      const drawing = drawCell(container, cell, language, registry).catch((error) =>
        showSource(container, JSON.stringify(cell, null, 2), error)
      );
      // The text can define macros for the outputs below it, which would be drawn first.
      if (cell?.cell_type === 'markdown') await drawing;
    }
  } catch (error) {
    showSource(notebook, source, error);
  }
}

// Draw every notebook on the page. Safe to call again after each htmx swap.
export function initIpynb() {
  document.querySelectorAll<HTMLElement>('.jupyter.notebook:not([hx-history])').forEach((notebook) => {
    // On back/forward, let htmx fetch the page again instead of restoring the drawing.
    notebook.setAttribute('hx-history', 'false');
    void drawNotebook(notebook);
  });
}
