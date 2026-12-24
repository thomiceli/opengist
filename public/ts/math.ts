// Draws the formulas of rendered Markdown: the elements marked by
// internal/render/markdown_math.go, and ```math code blocks. MathJax is only
// loaded on pages that have some.
const drawn = new WeakSet<Element>();

// Safe to call again after new content is added to the page.
export async function initMath() {
    if (!document.querySelector('.math, code.language-math')) return;
    const { newTypesetter } = await import('./mathjax');
    const typesetter = await newTypesetter();

    document.querySelectorAll('code.language-math').forEach((code) => {
        const formula = document.createElement('span');
        formula.className = 'math';
        formula.textContent = `$$${code.textContent}$$`;
        (code.closest('.code-block-wrapper') ?? code.closest('pre') ?? code).replaceWith(formula);
    });

    document.querySelectorAll<HTMLElement>('.math').forEach((formula) => {
        if (drawn.has(formula)) return;
        drawn.add(formula);
        // On back/forward, htmx restores the formula as it was drawn. Keep its source
        // to draw it again. MathJax doesn't know $`...`$, which is GitHub's own.
        formula.dataset.source ??= formula.textContent!.replace(/^\$`(.*)`\$$/s, '$$$1$$');
        formula.textContent = formula.dataset.source;
        void typesetter.typeset(formula);
    });
}
