import '@jupyterlab/mathjax-extension/style/base.css';
import { MathJaxTypesetter } from '@jupyterlab/mathjax-extension';
import type { MmlNode } from '@mathjax/src/mjs/core/MmlTree/MmlNode.js';
import type { TeX } from '@mathjax/src/mjs/input/tex.js';
import { BegingroupStack } from '@mathjax/src/mjs/input/tex/begingroup/BegingroupStack.js';

// Draws the LaTeX formulas found in an element, with the same engine as GitHub
// and Jupyter. It weighs a lot, so only import this file where there is math.
export const typesetter = new MathJaxTypesetter();

// Browsers hang on about 100 nested fractions. This counts every element of the
// formula, and still leaves room for 10 levels of continued fractions.
const MAX_DEPTH = 80;
const depth = (node: MmlNode): number => 1 + Math.max(0, ...(node.childNodes ?? []).map(depth));

let page: Element | null = null;
let macros: BegingroupStack | undefined;

// Load MathJax. Call it before drawing the formulas of a page.
//
// The formulas of a page share the macros and labels they define. htmx changes
// pages without a reload, so drop those of the previous page, or a gist that
// redefines \vec would change it on every page visited after it.
export async function loadMathJax() {
    const mathDocument = await typesetter.mathDocument();
    if (page === document.body.firstElementChild) return;
    page = document.body.firstElementChild;

    const tex = mathDocument.inputJax[0] as TeX<any, any, any>;
    // The formulas still waiting to be drawn come first.
    void mathDocument.whenReady(async () => {
        if (!macros) {
            macros = new BegingroupStack(tex.parseOptions);
            tex.postFilters.add(({ data }: any) => {
                if (depth(data.root) > MAX_DEPTH) throw new Error('This formula has too many nested levels');
            });
        }
        macros.sandbox();
        tex.reset();
        // The same label may come up twice on a page, in two files for example.
        tex.parseOptions.options.ignoreDuplicateLabels = true;
    });
}
