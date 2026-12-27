import '@jupyterlab/mathjax-extension/style/base.css';
import { MathJaxTypesetter } from '@jupyterlab/mathjax-extension';
import { TEX_PACKAGES } from '@jupyterlab/mathjax-extension/lib/tex.js';
import type { MathDocument } from '@mathjax/src/mjs/core/MathDocument.js';
import { STATE } from '@mathjax/src/mjs/core/MathItem.js';
import type { MmlNode } from '@mathjax/src/mjs/core/MmlTree/MmlNode.js';
import { TeX } from '@mathjax/src/mjs/input/tex.js';
import { FindTeX } from '@mathjax/src/mjs/input/tex/FindTeX.js';
import { mathjax } from '@mathjax/src/mjs/mathjax.js';
import DOMPurify from 'dompurify';

// Draws the LaTeX formulas found in an element, with the same engine as GitHub
// and Jupyter. It weighs a lot, so only import this file where there is math.

// One formula can freeze the page, so refuse those that ask too much of a
// browser. About 100 nested fractions hang it: this counts every element of the
// formula, and still leaves room for 10 levels of continued fractions.
const MAX_DEPTH = 80;
// Elements and characters. The largest formulas of real notebooks have 1,100,
// and it already takes almost a second to draw 10,000.
const MAX_SIZE = 10000;
// For all the formulas of a text, per character of their source. Real files need
// less than 3, but a macro of a few characters can repeat a large formula.
const MAX_GROWTH = 3;
// Milliseconds to read the formulas of a text, plus a fifth of one per character.
// Some commands take time without adding anything to count. Real formulas need 10
// times less.
const MAX_TIME = 500;
// Characters of a text to look for formulas in. MathJax starts its search again at
// every \begin, which can take minutes in a longer text, before any other limit
// applies. Real files need less than 2,000.
export const MAX_LENGTH = 10000;

// Commands that KaTeX has and MathJax doesn't. VS Code draws notebooks with KaTeX, so
// real ones use them. An author's own definition replaces these.
const MACROS = {
    argmax: '\\operatorname*{arg\\,max}',
    argmin: '\\operatorname*{arg\\,min}',
    bm: ['\\boldsymbol{#1}', 1],
    bold: ['\\mathbf{#1}', 1],
    dag: '\\dagger',
    real: '\\Re',
    N: '\\mathbb{N}',
    R: '\\mathbb{R}',
    Z: '\\mathbb{Z}',
    Alpha: '\\mathrm{A}',
    Beta: '\\mathrm{B}',
    Chi: '\\mathrm{X}',
    Epsilon: '\\mathrm{E}',
    Eta: '\\mathrm{H}',
    Iota: '\\mathrm{I}',
    Kappa: '\\mathrm{K}',
    Mu: '\\mathrm{M}',
    Nu: '\\mathrm{N}',
    Omicron: '\\mathrm{O}',
    Rho: '\\mathrm{P}',
    Tau: '\\mathrm{T}',
    Zeta: '\\mathrm{Z}',
};

const depth = (node: MmlNode): number => 1 + Math.max(0, ...(node.childNodes ?? []).map(depth));

function limitFormulas(
    { parseOptions, preFilters, postFilters }: TeX<any, any, any>,
    mathDocument: MathDocument<any, any, any>,
) {
    let size = 0;
    let left = MAX_SIZE;
    let time = MAX_TIME;
    let last = 0;
    preFilters.add(({ math }: any) => {
        size = 0;
        left += MAX_GROWTH * math.math.length;
        time += math.math.length / 5;
        last = performance.now();
    });
    // Count while MathJax reads the formula, to stop before it takes too long. It has
    // a second parser for the text inside a formula.
    const textParser = parseOptions.packageData.get('textmacros') as { parseOptions: typeof parseOptions };
    for (const { nodeFactory } of [parseOptions, textParser.parseOptions]) {
        for (const kind of ['node', 'text']) {
            const create = nodeFactory.get(kind) as (...args: any[]) => any;
            nodeFactory.set(kind, (factory, ...args: any[]) => {
                const added = kind === 'text' ? args[0]?.length ?? 0 : 1;
                const now = performance.now();
                size += added;
                left -= added;
                time -= now - last;
                last = now;
                if (size > MAX_SIZE || left < 0 || time < 0) throw new Error('This formula is too large');
                return create(factory, ...args);
            });
        }
    }
    // After MathJax's own filters (below 0), which remove empty scripts, and before those
    // for proofs (above 0), which take long on a deep formula.
    postFilters.add(({ data }: any) => {
        if (depth(data.root) > MAX_DEPTH) throw new Error('This formula has too many nested levels');
    }, 0);
    // MathJax draws a tall bracket with up to 500 copies of a character, at 3 KB of
    // memory each. Count them before the formula goes in the page. A formula without
    // any stays, even when nothing is left.
    mathDocument.addRenderAction('limit', STATE.TYPESET + 1, () => {
        for (const math of mathDocument.math) {
            const copies = [...math.typesetRoot.querySelectorAll('mjx-ext')].map((e) => e.textContent).join('').length;
            if (copies > Math.max(left, 0)) {
                mathDocument.options.typesetError(mathDocument, math, new Error('This formula is too large'));
            } else {
                left -= copies;
            }
        }
    });
}

// Not every dollar sign starts a formula. With nothing in between, they are text.
// In an HTML output they can be prices, so there tell them apart like Pandoc: no
// space inside $...$, and no digit after the last dollar sign. No letter or other
// dollar sign either, for $HOME/$USER and price ranges such as $$ - $$$.
class FindFormulas extends FindTeX<any, any, any> {
    inHTML = () => false;

    findMath(strings: string[]) {
        return super.findMath(strings.map((text) => (text.length > MAX_LENGTH ? '' : text)));
    }

    protected findEnd(...args: Parameters<FindTeX<any, any, any>['findEnd']>) {
        const formula = super.findEnd(...args);
        const isPrice = this.inHTML() && formula?.open?.startsWith('$') && (
            /^(\.?\d|[a-z_$])/i.test(args[0].slice(formula.end.n!)) ||
            (formula.open === '$' && /^\s|\s$/.test(formula.math))
        );
        return isPrice || !formula?.math.trim() ? null! : formula;
    }
}

// Formulas can define macros and colours for the ones that come after them. Use a
// typesetter for each author, or one could change the formulas of another.
export async function newTypesetter(): Promise<MathJaxTypesetter> {
    const typesetter = new MathJaxTypesetter();
    const { outputJax } = await typesetter.mathDocument();

    const finder = new FindFormulas({ inlineMath: [['$', '$'], ['\\(', '\\)']] });
    const tex = new TeX<any, any, any>({ packages: TEX_PACKAGES, macros: MACROS, FindTeX: finder });

    // JupyterLab gives the same document, with the same macros, to every typesetter.
    const mathDocument = mathjax.document(document, { InputJax: tex, OutputJax: outputJax });
    limitFormulas(tex, mathDocument);
    finder.inHTML = () => mathDocument.options.elements?.[0].dataset.mimeType === 'text/html';
    // Check links like those outside of formulas. MathJax's own check isn't strict enough.
    (mathDocument as any).safe.filterMethods.filterURL = (_safe: unknown, url: string) =>
        DOMPurify.isValidAttribute('a', 'href', url) ? url : null;
    typesetter['_mathDocument'] = mathDocument;
    return typesetter;
}
