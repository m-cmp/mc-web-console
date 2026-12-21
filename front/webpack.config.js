const Webpack = require("webpack");
const { globSync } = require("glob");
const CopyWebpackPlugin = require("copy-webpack-plugin");
const MiniCssExtractPlugin = require("mini-css-extract-plugin");
const { WebpackManifestPlugin } = require("webpack-manifest-plugin");
const TerserPlugin = require("terser-webpack-plugin");
const LiveReloadPlugin = require("webpack-livereload-plugin");
const WebpackLicensePlugin = require("webpack-license-plugin");
const fs = require("fs");
const path = require("path");

const THIRD_PARTY_LICENSES_FILE = "third-party-licenses.txt";

const configurator = {
  entries: function(){
    var entries = {
      // application.js: jQuery expose, Bootstrap 등 전역 JS — jstree 스타일은 application.scss에서 @import
      application: ['./assets/js/application.js', './assets/css/application.scss'],
    }
    // globSync("./assets/*/*.*").forEach((entry) => {
    globSync("assets/*/*/*.*").map(e => `./${e}`).forEach((entry) => {
      if (entry === './assets/css/application.scss') {
        return
      }

      let key = entry.replace(/(\.\/assets\/(src|js|css|go)\/)|\.(ts|js|s[ac]ss|go)/g, '')
      if(key.startsWith("_") || (/(ts|js|s[ac]ss|go)$/i).test(entry) == false) {
        return
      }

      if( entries[key] == null) {
        entries[key] = [entry]
        return
      }

      entries[key].push(entry)
    })
    globSync("assets/*/*/*/*.*").map(e => `./${e}`).forEach((entry) => {
      if (entry === './assets/css/application.scss') {
        return
      }

      let key = entry.replace(/(\.\/assets\/(src|js|css|go)\/)|\.(ts|js|s[ac]ss|go)/g, '')
      if(key.startsWith("_") || (/(ts|js|s[ac]ss|go)$/i).test(entry) == false) {
        return
      }

      if( entries[key] == null) {
        entries[key] = [entry]
        return
      }

      entries[key].push(entry)
    })

    globSync("assets/*/*/*/*/*.*").map(e => `./${e}`).forEach((entry) => {
      if (entry === './assets/css/application.scss') {
        return
      }

      let key = entry.replace(/(\.\/assets\/(src|js|css|go)\/)|\.(ts|js|s[ac]ss|go)/g, '')
      if(key.startsWith("_") || (/(ts|js|s[ac]ss|go)$/i).test(entry) == false) {
        return
      }

      if( entries[key] == null) {
        entries[key] = [entry]
        return
      }

      entries[key].push(entry)
    })

    globSync("assets/*/*/*/*/*/*.*").map(e => `./${e}`).forEach((entry) => {
      if (entry === './assets/css/application.scss') {
        return
      }

      let key = entry.replace(/(\.\/assets\/(src|js|css|go)\/)|\.(ts|js|s[ac]ss|go)/g, '')
      if(key.startsWith("_") || (/(ts|js|s[ac]ss|go)$/i).test(entry) == false) {
        return
      }

      if( entries[key] == null) {
        entries[key] = [entry]
        return
      }

      entries[key].push(entry)
    })

    globSync("assets/*/*/*/*/*/*/*.*").map(e => `./${e}`).forEach((entry) => {
      if (entry === './assets/css/application.scss') {
        return
      }

      let key = entry.replace(/(\.\/assets\/(src|js|css|go)\/)|\.(ts|js|s[ac]ss|go)/g, '')
      if(key.startsWith("_") || (/(ts|js|s[ac]ss|go)$/i).test(entry) == false) {
        return
      }

      if( entries[key] == null) {
        entries[key] = [entry]
        return
      }

      entries[key].push(entry)
    })
    
    return entries
  },

  plugins() {
    var plugins = [
      new Webpack.ProvidePlugin({
        $: "jquery",
        jQuery: "jquery"
      }),
      new MiniCssExtractPlugin({filename: "[name].[contenthash].css"}),
      new CopyWebpackPlugin({
        patterns: [{
          from: "./assets",
          globOptions: {
            ignore: [
              "**/assets/css/**",
              "**/assets/js/**",
              "**/assets/src/**",
            ]
          }
        }],
      }),
      new Webpack.LoaderOptionsPlugin({minimize: true,debug: false}),
      new WebpackManifestPlugin({fileName: "manifest.json",publicPath: ""})
    ];

    return plugins
  },

  moduleOptions: function() {
    return {
      rules: [
        {
          test: /\.s[ac]ss$/,
          use: [
            MiniCssExtractPlugin.loader,
            { loader: "css-loader", options: {sourceMap: true}},
            { loader: "postcss-loader", options: {sourceMap: true}},
            { loader: "sass-loader", options: {sourceMap: true, sassOptions: {quietDeps: true, silenceDeprecations: ['legacy-js-api', 'import', 'global-builtin', 'color-functions']}}}
          ]
        },
        { test: /\.tsx?$/, use: "ts-loader", exclude: /node_modules/},
        { test: /\.jsx?$/,loader: "babel-loader",exclude: /node_modules/ },
        // Inline only small files. Without a limit every font (Inter, tabler-icons
        // woff2/woff/ttf) was base64-encoded into application.css (~12MB); larger
        // files now fall back to file-loader and are emitted as separate hashed files.
        { test: /\.(woff|woff2|ttf|svg)(\?v=\d+\.\d+\.\d+)?$/,use: { loader: "url-loader", options: { limit: 8192 } }},
        { test: /\.eot(\?v=\d+\.\d+\.\d+)?$/,use: "file-loader" },
        { test: /\.go$/, use: "gopherjs-loader"},
        { test: /\.(png|jpg|gif|ico)$/, use: "file-loader" }
      ]
    }
  },

  // Packages pulled in only through Sass @import / url("~pkg/...") are inlined by
  // sass-loader and never become webpack modules, so the license plugin cannot
  // see them. Collect them from the stylesheet sources instead.
  stylesheetPackageDirs: function() {
    const names = new Set()
    globSync("assets/css/**/*.{scss,sass,css}").forEach((file) => {
      const src = fs.readFileSync(file, "utf8")
      for (const m of src.matchAll(/~((?:@[\w.-]+\/)?[\w.-]+)\//g)) {
        names.add(m[1])
      }
    })
    return [...names].sort()
      .map((name) => path.join(__dirname, "node_modules", name))
      .filter((dir) => fs.existsSync(path.join(dir, "package.json")))
  },

  // Third-party code copied into assets/ instead of being installed from npm.
  // assets/js/common/theme/tabler.js is a Tabler build that also contains
  // Bootstrap, Popper, IMask and autosize; their header comments are stripped
  // by the minifier, so the notices are kept here.
  vendoredLicenses: [
    {
      name: "Tabler 1.0.0-beta20 (vendored: assets/css/tabler.css, assets/js/common/theme/*.js)",
      license: "MIT",
      copyright: "Copyright (c) 2018-2023 The Tabler Authors\nCopyright (c) 2018-2023 codecalm.net Pawe\u0142 Kuna"
    },
    {
      name: "Bootstrap 5.3.1 (vendored inside assets/js/common/theme/tabler.js)",
      license: "MIT",
      file: "node_modules/bootstrap/LICENSE"
    },
    {
      name: "Popper (vendored inside assets/js/common/theme/tabler.js)",
      license: "MIT",
      file: "node_modules/@popperjs/core/LICENSE.md"
    },
    {
      name: "IMask (vendored inside assets/js/common/theme/tabler.js)",
      license: "MIT",
      copyright: "Copyright (c) 2016 uNmAnNeR"
    },
    {
      name: "autosize (vendored inside assets/js/common/theme/tabler.js)",
      license: "MIT",
      copyright: "Copyright (c) 2015 Jack Moore"
    },
    {
      name: "Inter font (vendored: assets/css/inter/*)",
      license: "OFL-1.1",
      file: "assets/css/inter/LICENSE.txt"
    }
  ],

  mitLicenseText: function(copyright) {
    return [
      "MIT License",
      "",
      copyright,
      "",
      "Permission is hereby granted, free of charge, to any person obtaining a copy",
      "of this software and associated documentation files (the \"Software\"), to deal",
      "in the Software without restriction, including without limitation the rights",
      "to use, copy, modify, merge, publish, distribute, sublicense, and/or sell",
      "copies of the Software, and to permit persons to whom the Software is",
      "furnished to do so, subject to the following conditions:",
      "",
      "The above copyright notice and this permission notice shall be included in all",
      "copies or substantial portions of the Software.",
      "",
      "THE SOFTWARE IS PROVIDED \"AS IS\", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR",
      "IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,",
      "FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE",
      "AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER",
      "LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,",
      "OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE",
      "SOFTWARE."
    ].join("\n")
  },

  // Fallback for packages whose license file name the plugin does not look for
  // (it only matches /^licen[cs]e/, e.g. jquery-ujs ships "MIT-LICENSE").
  findLicenseText: function(packageName) {
    const dir = path.join(__dirname, "node_modules", packageName)
    if (!fs.existsSync(dir)) {
      return null
    }
    const file = fs.readdirSync(dir).find((f) => /(licen[cs]e|copying)/i.test(f))
    return file ? fs.readFileSync(path.join(dir, file), "utf8") : null
  },

  // Packages whose package.json has no "license" field. The override key must
  // include the installed version, so it is read from node_modules.
  licenseOverrides: function() {
    const overrides = {}
    const missingField = {
      "@tabler/icons-webfont": "MIT" // ships an MIT LICENSE file
    }
    Object.entries(missingField).forEach(([name, license]) => {
      const pkgFile = path.join(__dirname, "node_modules", name, "package.json")
      if (fs.existsSync(pkgFile)) {
        overrides[`${name}@${require(pkgFile).version}`] = license
      }
    })
    return overrides
  },

  renderLicenses: function(packages) {
    const separator = "-".repeat(80)
    const missing = []
    const parts = [
      "Third-party software bundled in mc-web-console front assets",
      "",
      "Each entry lists the package name, version, license and the license text",
      "shipped with that package.",
      ""
    ]
    const sorted = [...packages].sort((a, b) => a.name.localeCompare(b.name))
    // Apache-2.0 text has no per-project copyright line, so a package that ships
    // no license file (e.g. @orchidjs/sifter) can use the text from another
    // bundled Apache-2.0 package.
    const apacheText = (sorted.find((p) => p.license === "Apache-2.0" && p.licenseText) || {}).licenseText
    sorted.forEach((pkg) => {
      let text = pkg.licenseText || configurator.findLicenseText(pkg.name)
      if (!text && pkg.license === "Apache-2.0" && apacheText) {
        text = `(${pkg.name} ships no license file; standard Apache-2.0 text follows.)\n\n${apacheText}`
      }
      if (!pkg.license || !text) {
        missing.push(`${pkg.name}@${pkg.version}`)
      }
      parts.push(separator)
      parts.push(`Package: ${pkg.name}`)
      parts.push(`Version: ${pkg.version}`)
      parts.push(`License: ${pkg.license || "UNKNOWN"}`)
      if (pkg.repository) {
        parts.push(`Repository: ${pkg.repository}`)
      }
      parts.push("")
      parts.push((text || "(license text not found)").trim())
      if (pkg.noticeText) {
        parts.push("")
        parts.push(pkg.noticeText.trim())
      }
      parts.push("")
    })
    configurator.vendoredLicenses.forEach((v) => {
      const file = v.file && path.join(__dirname, v.file)
      const text = v.copyright
        ? configurator.mitLicenseText(v.copyright)
        : (fs.existsSync(file) ? fs.readFileSync(file, "utf8") : null)
      if (!text) {
        missing.push(v.name)
      }
      parts.push(separator)
      parts.push(`Package: ${v.name}`)
      parts.push(`License: ${v.license}`)
      parts.push("")
      parts.push((text || "(license text not found)").trim())
      parts.push("")
    })
    // Report, but do not fail the build.
    if (missing.length > 0) {
      console.warn(`[third-party-licenses] missing license type or text: ${missing.join(", ")}`)
    }
    return parts.join("\n")
  },

  licensePlugins: function() {
    // webpack-license-plugin always writes a JSON report as well; it is dropped
    // below so that only THIRD_PARTY_LICENSES_FILE ships.
    const jsonReport = "third-party-licenses.json"
    return [
      new WebpackLicensePlugin({
        outputFilename: jsonReport,
        includeNoticeText: true,
        licenseOverrides: configurator.licenseOverrides(),
        includePackages: () => configurator.stylesheetPackageDirs(),
        additionalFiles: {
          [THIRD_PARTY_LICENSES_FILE]: (packages) => configurator.renderLicenses(packages)
        }
      }),
      {
        apply(compiler) {
          compiler.hooks.thisCompilation.tap("DropLicenseJsonReport", (compilation) => {
            compilation.hooks.processAssets.tap({
              name: "DropLicenseJsonReport",
              stage: Webpack.Compilation.PROCESS_ASSETS_STAGE_REPORT
            }, () => {
              if (compilation.getAsset(jsonReport)) {
                compilation.deleteAsset(jsonReport)
              }
            })
          })
        }
      }
    ]
  },

  buildConfig: function(mode){
    // NOTE: build mode comes from webpack's --mode (argv.mode) first, then NODE_ENV,
    // then "development". `npm run build` (--mode production) and
    // `NODE_ENV=production npx webpack` therefore produce the same production
    // output; `npm run dev` (webpack --watch, no mode) stays development.
    const env = mode || process.env.NODE_ENV || "development";

    var config = {
      mode: env,
      entry: configurator.entries(),
      output: {
        filename: "[name].[contenthash].js",
        path: `${__dirname}/public/assets`,
        clean: true,
        library:[
          'webconsolejs', "[name]"
        ]
      },
      plugins: configurator.plugins(),
      module: configurator.moduleOptions(),
      resolve: {
        extensions: ['.ts', '.js', '.json']
      },
      stats: {
        errorDetails: true,
        errors: true,
        errorStack: true
      }
    }

    if( env === "development" ){
      config.plugins.push(new LiveReloadPlugin({appendScriptTag: true}))
      return config
    }

    const terser = new TerserPlugin({
      terserOptions: {
        compress: {},
        mangle: true,
        format: {
          comments: false,
        },
      },
      extractComments: false,
    })

    config.optimization = {
      minimizer: [terser]
    }

    config.plugins.push(...configurator.licensePlugins())

    return config
  }
}

module.exports = (env, argv) => configurator.buildConfig(argv && argv.mode)
