# Custom assets

To add custom assets to your Opengist instance, you can use the `$opengist-home/custom` directory (where `$opengist-home` is the directory where Opengist stores its data).

### Logo / Favicon

To add a custom logo or favicon, you can add your own image file to the `$opengist-home/custom` directory, then define the relative path in the config.

For example, if you have a logo file `logo.png` in the `$opengist-home/custom` directory, you can set the logo path in the config as follows:

#### YAML
```yaml
custom.logo: logo.png
```

#### Environment variable
```sh
export OG_CUSTOM_LOGO=logo.png
```

Same as the favicon:

#### YAML
```yaml
custom.favicon: favicon.png
```

#### Environment variable
```sh
export OG_CUSTOM_FAVICON=favicon.png
```

### Stylesheet

To add a custom stylesheet providing CSS overrides, you can add your `.css` file to the `$opengist-home/custom` directory, then define the relative path in the config.
The custom stylesheet is loaded after Opengist's own stylesheets and is not preprocessed. Colors that users set in their style settings still apply on top of it.

For example, if you have a stylesheet `overrides.css` in the `$opengist-home/custom` directory, you can set the stylesheet path in the config as follows:

#### YAML
```yaml
custom.css: overrides.css
```

#### Environment variable
```sh
export OG_CUSTOM_CSS=overrides.css
```

::: warning
Gist pages only load fonts and stylesheets served by your Opengist instance, so fonts and `@import` rules pointing to other domains (Google Fonts, for example) are blocked there. Put these files in the `$opengist-home/custom` directory too, and reference them with a relative path, like `url(fonts/my-font.woff2)`.
:::

### Instance Name

It is also possible to set a name for your instance, that would be displayed in the title bar instead of 'Opengist'.

#### YAML
```yaml
custom.name: My Gists
```

#### Environment variable
```sh
export OG_CUSTOM_NAME="My Gists"
```
