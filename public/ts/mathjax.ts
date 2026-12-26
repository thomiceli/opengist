import '@jupyterlab/mathjax-extension/style/base.css';
import { MathJaxTypesetter } from '@jupyterlab/mathjax-extension';
import { TEX_PACKAGES } from '@jupyterlab/mathjax-extension/lib/tex.js';
import type { MmlNode } from '@mathjax/src/mjs/core/MmlTree/MmlNode.js';
import { TeX } from '@mathjax/src/mjs/input/tex.js';
import { mathjax } from '@mathjax/src/mjs/mathjax.js';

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

const depth = (node: MmlNode): number => 1 + Math.max(0, ...(node.childNodes ?? []).map(depth));

function limitFormulas({ parseOptions, preFilters, postFilters }: TeX<any, any, any>) {
    let size = 0;
    let left = MAX_SIZE;
    preFilters.add(({ math }: any) => {
        size = 0;
        left += MAX_GROWTH * math.math.length;
    });
    // Count while MathJax reads the formula, to stop before it takes too long.
    const { nodeFactory } = parseOptions;
    for (const kind of ['node', 'text']) {
        const create = nodeFactory.get(kind) as (...args: any[]) => any;
        nodeFactory.set(kind, (factory, ...args: any[]) => {
            const added = kind === 'text' ? args[0]?.length ?? 0 : 1;
            size += added;
            left -= added;
            if (size > MAX_SIZE || left < 0) throw new Error('This formula is too large');
            return create(factory, ...args);
        });
    }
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
