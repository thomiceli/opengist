import '@jupyterlab/mathjax-extension/style/base.css';
import { MathJaxTypesetter } from '@jupyterlab/mathjax-extension';
import { TEX_PACKAGES } from '@jupyterlab/mathjax-extension/lib/tex.js';
import type { MmlNode } from '@mathjax/src/mjs/core/MmlTree/MmlNode.js';
import { TeX } from '@mathjax/src/mjs/input/tex.js';
import { mathjax } from '@mathjax/src/mjs/mathjax.js';

// Draws the LaTeX formulas found in an element, with the same engine as GitHub
// and Jupyter. It weighs a lot, so only import this file where there is math.

// Browsers hang on about 100 nested fractions. This counts every element of the
// formula, and still leaves room for 10 levels of continued fractions.
const MAX_DEPTH = 80;

const depth = (node: MmlNode): number => 1 + Math.max(0, ...(node.childNodes ?? []).map(depth));

function limitFormulas({ postFilters }: TeX<any, any, any>) {
    postFilters.add(({ data }: any) => {
        if (depth(data.root) > MAX_DEPTH) throw new Error('This formula has too many nested levels');
    });
}

// Formulas can define macros and colours for the ones that come after them. Use a
// typesetter for each author, or one could change the formulas of another.
export async function newTypesetter(): Promise<MathJaxTypesetter> {
    const typesetter = new MathJaxTypesetter();
    const { outputJax } = await typesetter.mathDocument();

    const tex = new TeX<any, any, any>({ packages: TEX_PACKAGES, inlineMath: [['$', '$'], ['\\(', '\\)']] });
    limitFormulas(tex);

    // JupyterLab gives the same document, with the same macros, to every typesetter.
    typesetter['_mathDocument'] = mathjax.document(document, { InputJax: tex, OutputJax: outputJax });
    return typesetter;
}
