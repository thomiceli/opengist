// LaTeX math in Markdown.
//
// The Markdown renderer puts the source of each formula, dollar signs included,
// in an element with the class "math" (see internal/render/markdown_math.go).
// KaTeX replaces it with the formula. It is a large library, so it is only loaded
// by the pages that have math.

let katexModule: Promise<typeof import('katex')> | undefined;

// Anyone can write a short formula that freezes the page for its readers, with
// macros that expand to a huge one or with hundreds of nested fractions. Those
// keep their source. Real formulas stay well below these limits.
const DEFINES_MACRO = /\\([egx]?def|let|futurelet|(re)?newcommand|providecommand)(?![a-zA-Z@])/;
const MAX_LENGTH = 10000;
const MAX_ELEMENTS = 20000;
const MAX_DEPTH = 200;

const depth = (el: Element): number => 1 + Math.max(0, ...Array.from(el.children, depth));

async function renderMath(el: Element) {
    const source = el.textContent || '';
    // A rendered formula has child elements, a source is only text.
    if (el.firstElementChild || source.length > MAX_LENGTH || DEFINES_MACRO.test(source)) return;

    katexModule ??= import('katex');
    const { default: katex } = await katexModule;

    const formula = document.createElement('span');
    const displayMode = source.startsWith('$$');
    const dollars = displayMode ? 2 : 1;
    try {
        // Invalid LaTeX is displayed in red instead of throwing.
        katex.render(source.slice(dollars, -dollars), formula, {
            displayMode,
            throwOnError: false,
            maxSize: 20,
        });
        if (formula.querySelectorAll('*').length > MAX_ELEMENTS || depth(formula) > MAX_DEPTH) return;
        el.replaceChildren(...formula.childNodes);
    } catch (err) {
        console.error('Could not render math: ', err);
    }
}

// Formulas are rendered when they get close to the viewport, each in its own
// task, to keep pages with thousands of them responsive.
const observer = new IntersectionObserver((entries) => {
    entries.filter((entry) => entry.isIntersecting).forEach(({ target }) => {
        observer.unobserve(target);
        setTimeout(() => renderMath(target));
    });
}, { rootMargin: '1000px' });

// Safe to call again after each htmx swap.
export function initMath() {
    document.querySelectorAll('.math').forEach((el) => observer.observe(el));
}

// The whole page gets printed, not only what is close to the viewport.
window.addEventListener('beforeprint', () => document.querySelectorAll('.math').forEach(renderMath));
