// Draws the formulas of rendered Markdown: the elements marked by
// internal/render/markdown_math.go, and ```math code blocks. MathJax is only
// loaded on pages that have some.
const drawn = new WeakSet<Element>();

// Safe to call again after new content is added to the page.
export async function initMath() {
    if (!document.querySelector('.markdown :is(.math, code.language-math)')) return;
    const { newTypesetter } = await import('./mathjax');

    document.querySelectorAll('.markdown code.language-math').forEach((code) => {
        const formula = document.createElement('span');
        formula.className = 'math';
        const source = code.textContent!.trim();
        formula.textContent = source.startsWith('$$') ? source : `$$${source}$$`;
        (code.closest('.code-block-wrapper') ?? code.closest('pre') ?? code).replaceWith(formula);
    });

    const boxes = [...document.querySelectorAll('.markdown')].map((box) =>
        [...box.querySelectorAll<HTMLElement>('.math')].filter((formula) => !drawn.has(formula))
    );
    boxes.flat().forEach((formula) => drawn.add(formula));

    let lastPause = performance.now();
    for (const formulas of boxes.filter((box) => box.length)) {
        // Files, previews and comments can have different authors: don't share macros.
        const typesetter = await newTypesetter();
        for (const formula of formulas) {
            // Drawing hundreds of formulas takes seconds: let the page respond meanwhile.
            if (performance.now() - lastPause > 50) {
                await new Promise((resolve) => setTimeout(resolve));
                lastPause = performance.now();
            }
            if (!formula.isConnected) continue;
            // On back/forward, htmx restores the formula as it was drawn. Keep its source
            // to draw it again. MathJax doesn't know $`...`$, which is GitHub's own.
            formula.dataset.source ??= formula.textContent!.replace(/^\$`(.*)`\$$/s, '$$$1$$');
            formula.textContent = formula.dataset.source;
            await typesetter.typeset(formula);
            // The preview of a gist in a list is a link, which can't hold other links.
            if (formula.closest('a')) formula.querySelectorAll('a').forEach((link) => link.replaceWith(...link.childNodes));
        }
    }
}
