// Draws the formulas of rendered Markdown: the elements marked by
// internal/render/markdown_math.go, and ```math code blocks. MathJax is only
// loaded on pages that have some.

// Milliseconds of drawing after which the rest of the page keeps its source. The
// largest of 132 real files takes 1,700, or 7,000 on a processor 4 times slower.
const MAX_TIME = 10000;
// The same for elements and characters, which need 2 KB of memory each. Ten real files
// in one gist have up to 187,000 of them.
const MAX_SIZE = 300000;

const taken = new WeakSet<Element>();
// The code blocks that formulas took the place of.
const blocks = new WeakMap<Element, Element>();

// Safe to call again after new content is added to the page.
export async function initMath() {
    if (!document.querySelector('.markdown :is(.math, code.language-math)')) return;
    const { MAX_LENGTH, newTypesetter } = await import('./mathjax');

    // Take them all now: this can be called again while they are being drawn.
    const boxes = [...document.querySelectorAll('.markdown')].map((box) =>
        [...box.querySelectorAll<HTMLElement>('.math, code.language-math')].filter((formula) => !taken.has(formula))
    );
    boxes.flat().forEach((formula) => taken.add(formula));

    let spent = 0;
    let drawn = 0;
    for (const formulas of boxes.filter((box) => box.length)) {
        // Files, previews and comments can have different authors: don't share macros.
        const typesetter = await newTypesetter();
        const mathDocument = await typesetter.mathDocument();

        while (formulas.length && spent < MAX_TIME && drawn < MAX_SIZE) {
            const start = performance.now();
            // MathJax measures the formulas it draws together only once, which is much
            // faster in a long paragraph. Draw a few at a time for the page to respond.
            const group: HTMLElement[] = [];
            for (let size = 0; formulas.length && size < 1000; ) {
                const formula = formulas.shift()!;
                // MathJax doesn't look at one that is too long. Leave its code block in place.
                if (!formula.isConnected || sourceOf(formula).length > MAX_LENGTH) continue;
                group.push(prepare(formula));
                size += 20 + group.at(-1)!.textContent!.length;
            }
            mathDocument.options.elements = group;
            await mathDocument.clear().renderPromise();
            for (const formula of group) drawn += formula.querySelectorAll('*').length + formula.textContent!.length;
            group.forEach(tidy);
            spent += performance.now() - start;
            await new Promise((resolve) => setTimeout(resolve));
        }
    }
}

// Returns the element to draw, with the source of its formula in it.
function prepare(el: HTMLElement): HTMLElement {
    let formula = el;
    if (el.localName === 'code') {
        formula = document.createElement('span');
        formula.className = 'math';
        taken.add(formula);
        const block = el.closest('.code-block-wrapper') ?? el.closest('pre')!;
        blocks.set(formula, block);
        block.replaceWith(formula);
    }
    // On back/forward, htmx restores the formula as it was drawn. Keep its source to
    // draw it again.
    formula.dataset.source ??= sourceOf(el);
    formula.textContent = formula.dataset.source;
    return formula;
}

// The preview of a gist in a list is a link. It can't hold other links, and it can
// end in the middle of a formula.
function tidy(formula: HTMLElement) {
    if (!formula.closest('a')) return;
    formula.querySelectorAll('a').forEach((link) => link.replaceWith(...link.childNodes));
    if (formula.querySelector('mjx-merror')) formula.replaceWith(blocks.get(formula) ?? formula.dataset.source!);
}

// MathJax wants dollar signs around a formula, and doesn't know $`...`$, which is
// GitHub's own.
function sourceOf(el: HTMLElement): string {
    const text = el.textContent!.trim();
    if (el.localName === 'code') return text.startsWith('$$') ? text : `$$${text}$$`;
    return text.replace(/^\$`(.*)`\$$/s, '$$$1$$');
}
