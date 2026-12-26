// Draws the formulas of rendered Markdown: the elements marked by
// internal/render/markdown_math.go, and ```math code blocks. MathJax is only
// loaded on pages that have some.
const taken = new WeakSet<Element>();
// The code blocks that formulas took the place of.
const blocks = new WeakMap<Element, Element>();

// Safe to call again after new content is added to the page.
export async function initMath() {
    if (!document.querySelector('.markdown :is(.math, code.language-math)')) return;
    const { newTypesetter } = await import('./mathjax');

    // Take them all now: this can be called again while they are being drawn.
    const boxes = [...document.querySelectorAll('.markdown')].map((box) =>
        [...box.querySelectorAll<HTMLElement>('.math, code.language-math')].filter((formula) => !taken.has(formula))
    );
    boxes.flat().forEach((formula) => taken.add(formula));

    let lastPause = performance.now();
    for (const formulas of boxes.filter((box) => box.length)) {
        // Files, previews and comments can have different authors: don't share macros.
        const typesetter = await newTypesetter();
        for (const el of formulas) {
            // Drawing hundreds of formulas takes seconds: let the page respond meanwhile.
            if (performance.now() - lastPause > 50) {
                await new Promise((resolve) => setTimeout(resolve));
                lastPause = performance.now();
            }
            if (!el.isConnected) continue;
            const formula = prepare(el);
            await typesetter.typeset(formula);
            tidy(formula);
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
