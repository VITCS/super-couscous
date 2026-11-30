import type { Metadata } from "next";
import MarketingEffects from "./effects";

const CODE_0 = "<code><span class=\"ln\">31</span><span class=\"kw\">export async function</span> <span class=\"fn\">refund</span>(req, res) {\n<span class=\"ln\">32</span>  <span class=\"kw\">const</span> { orderId, amount } = req.body;\n<span class=\"ln flag\">33</span>  <span class=\"kw\">await</span> db.query(<span class=\"str\">`UPDATE orders SET refunded=${amount}</span>\n<span class=\"ln flag\">34</span><span class=\"str\">    WHERE id=${orderId}`</span>);  <span class=\"cm\">// user input in SQL</span>\n<span class=\"ln\">35</span>  res.json({ ok: <span class=\"kw\">true</span> });\n<span class=\"ln\">36</span>}</code>";
const CODE_1 = "<code><span class=\"del\">- await db.query(`UPDATE orders SET refunded=${amount} WHERE id=${orderId}`);</span>\n<span class=\"add\">+ await db.query('UPDATE orders SET refunded=$1 WHERE id=$2', [amount, orderId]);</span></code>";

export const metadata: Metadata = {
  title: "BugSentry | Find, triage and fix vulnerabilities before they ship",
  description: "BugSentry watches every commit, pull request and AI-generated change for security bugs, then hands developers a fix they can merge.",
};

export default function HomePage() {
  return (
    <>

  {/* Announcement bar */}
  <div className="topbar">
    <div className="container topbar__inner">
      <p className="topbar__msg"><span className="badge-new">New</span> BugSentry Autopilot reviews every AI-written pull request in under 60 seconds. <a href="#">See how it works</a></p>
      <nav className="topbar__links">
        <a href="/login">Log in</a>
        <a href="#">Status</a>
        <a href="#contact">Talk to sales</a>
      </nav>
    </div>
  </div>

  {/* Main nav */}
  <header className="nav" id="nav">
    <div className="container nav__inner">
      <a href="#" className="logo" aria-label="BugSentry home">
        <img src="/assets/logo.svg" alt="BugSentry" width="168" height="32" />
      </a>

      <button className="nav__burger" aria-label="Open menu" aria-expanded="false"><span></span><span></span><span></span></button>

      <ul className="nav__menu">
        <li className="nav__item has-dd">
          <button className="nav__link">Platform <i className="chev"></i></button>
          <div className="dd">
            <div className="dd__col">
              <h6>Scanners</h6>
              <a href="#"><b>BugSentry Scan</b><small>Static analysis for 30+ languages</small></a>
              <a href="#"><b>BugSentry Deps</b><small>Dependency risk with real reachability</small></a>
              <a href="#"><b>BugSentry Secrets</b><small>Catch and rotate leaked keys</small></a>
            </div>
            <div className="dd__col">
              <h6>Intelligence</h6>
              <a href="#"><b>Autopilot</b><small>AI review for every pull request</small></a>
              <a href="#"><b>Triage AI</b><small>Auto-dismiss noise, explain the rest</small></a>
              <a href="#"><b>Watchtower</b><small>Package malware monitoring</small></a>
            </div>
          </div>
        </li>
        <li className="nav__item has-dd">
          <button className="nav__link">Use cases <i className="chev"></i></button>
          <div className="dd dd--single">
            <div className="dd__col">
              <a href="#"><b>Securing AI-generated code</b></a>
              <a href="#"><b>Supply chain defense</b></a>
              <a href="#"><b>Compliance (SOC 2, ISO 27001)</b></a>
              <a href="#"><b>Shift-left for platform teams</b></a>
              <a href="#"><b>Startups</b></a>
            </div>
          </div>
        </li>
        <li className="nav__item has-dd">
          <button className="nav__link">Developers <i className="chev"></i></button>
          <div className="dd">
            <div className="dd__col">
              <a href="#"><b>Documentation</b></a>
              <a href="#"><b>CLI reference</b></a>
              <a href="#"><b>API</b></a>
              <a href="#"><b>Changelog</b></a>
            </div>
            <div className="dd__col">
              <a href="/rules"><b>Rule library</b></a>
              <a href="/playground"><b>Sandbox</b></a>
              <a href="#"><b>Community</b></a>
            </div>
          </div>
        </li>
        <li className="nav__item has-dd">
          <button className="nav__link">Company <i className="chev"></i></button>
          <div className="dd dd--single">
            <div className="dd__col">
              <a href="#"><b>About us</b></a>
              <a href="#"><b>Careers</b></a>
              <a href="#"><b>Trust center</b></a>
              <a href="#contact"><b>Contact</b></a>
            </div>
          </div>
        </li>
        <li className="nav__item"><a className="nav__link" href="/pricing">Pricing</a></li>
      </ul>

      <div className="nav__cta">
        <a href="#contact" className="btn btn--ghost">Get a demo</a>
        <a href="/signup" className="btn btn--primary">Start free</a>
      </div>
    </div>
  </header>

  <main>
    {/* Hero */}
    <section className="hero">
      <div className="container hero__inner">
        <p className="hero__kicker reveal"><span className="pulse"></span> 1.2B lines of code scanned this month</p>
        <h1 className="reveal">Catch the bug<br /><span>before it ships.</span></h1>
        <p className="hero__lead reveal">BugSentry watches every commit, pull request and AI-generated change for security bugs, then hands your developers a fix they can merge in one click.</p>
        <form className="email-pill reveal" data-form="hero">
          <input type="email" placeholder="you@company.com" aria-label="Work email" required />
          <button className="btn btn--primary" type="submit">Get a demo</button>
        </form>
        <a href="/signup" className="link-arrow reveal">Or start scanning free <span>→</span></a>

        {/* Product illustration */}
        <div className="hero__demo reveal" id="playground">
          <div className="win">
            <div className="win__bar"><i></i><i></i><i></i><span>services/checkout/refund.ts</span></div>
            <div className="win__body">
              <pre className="code" dangerouslySetInnerHTML={{ __html: CODE_0 }} />
              <div className="finding">
                <div className="finding__head"><span className="sev">Critical</span> SQL injection in refund handler</div>
                <p><code>orderId</code> and <code>amount</code> come straight from the request body into a SQL string. An attacker can refund any order or dump the table.</p>
                <div className="finding__fix">
                  <span className="tag">Autopilot fix</span>
                  <pre dangerouslySetInnerHTML={{ __html: CODE_1 }} />
                </div>
                <div className="finding__meta"><span>● Reachable from POST /api/refund</span><button className="btn btn--sm btn--primary" type="button" data-toast="Fix pushed to PR #217">Merge fix</button></div>
              </div>
            </div>
          </div>
        </div>
      </div>
    </section>

    {/* Logos */}
    <section className="logos bg-tint">
      <div className="container">
        <p className="eyebrow center">Shipping safely with BugSentry</p>
        <div className="marquee">
          <div className="marquee__track">
            <img src="/assets/customers/northwind.svg" alt="Northwind" /><img src="/assets/customers/lumora.svg" alt="Lumora" /><img src="/assets/customers/orbitpay.svg" alt="OrbitPay" />
            <img src="/assets/customers/kitebase.svg" alt="Kitebase" /><img src="/assets/customers/helixa.svg" alt="Helixa" /><img src="/assets/customers/quarry.svg" alt="Quarry &amp; Co" />
            <img src="/assets/customers/northwind.svg" alt="" aria-hidden="true" /><img src="/assets/customers/lumora.svg" alt="" aria-hidden="true" /><img src="/assets/customers/orbitpay.svg" alt="" aria-hidden="true" />
            <img src="/assets/customers/kitebase.svg" alt="" aria-hidden="true" /><img src="/assets/customers/helixa.svg" alt="" aria-hidden="true" /><img src="/assets/customers/quarry.svg" alt="" aria-hidden="true" />
          </div>
        </div>

        <div className="why">
          <p className="eyebrow">Why BugSentry</p>
          <h2>Security your developers won’t mute</h2>
          <p className="why__lead">Fewer alerts, better fixes, and findings that show up where code is written — not in a dashboard nobody opens.</p>
        </div>
      </div>
    </section>

    {/* Feature grid */}
    <section className="icon-grid">
      <div className="container grid4">
        <article className="card reveal">
          <div className="ico"><svg viewBox="0 0 24 24"><path d="M4 7h16M4 12h10M4 17h6"/><circle cx="18" cy="16" r="3"/><path d="m20.2 18.2 1.8 1.8"/></svg></div>
          <h3>One scan, every risk</h3>
          <p>Code, dependencies, secrets and IaC in a single pass, with one prioritized list instead of four tools.</p>
        </article>
        <article className="card reveal">
          <div className="ico"><svg viewBox="0 0 24 24"><path d="M6 3v12a3 3 0 0 0 3 3h9"/><circle cx="6" cy="3" r="0"/><path d="M15 15l3 3-3 3"/><circle cx="18" cy="6" r="3"/></svg></div>
          <h3>Fixes, not tickets</h3>
          <p>Every finding arrives as a ready-to-merge patch in the pull request, written in your team’s style.</p>
        </article>
        <article className="card reveal">
          <div className="ico"><svg viewBox="0 0 24 24"><path d="M3 12h4l3-8 4 16 3-8h4"/></svg></div>
          <h3>Only what’s reachable</h3>
          <p>Call-graph analysis drops vulnerabilities your code never touches, cutting dependency noise by up to 85%.</p>
        </article>
        <article className="card reveal">
          <div className="ico"><svg viewBox="0 0 24 24"><path d="M12 3a6 6 0 0 0-6 6c0 2.4 1.4 3.6 2 5h8c.6-1.4 2-2.6 2-5a6 6 0 0 0-6-6z"/><path d="M9 18h6M10 21h4"/></svg></div>
          <h3>Learns your codebase</h3>
          <p>Triage AI remembers why you dismissed a finding and applies that reasoning to the next thousand.</p>
        </article>
      </div>
    </section>

    {/* Watchtower: Monitor / Contain / Block */}
    <section className="malware">
      <div className="container">
        <p className="eyebrow center">Watchtower</p>
        <h2 className="center">Stop malicious packages at the door</h2>
        <div className="pills" role="tablist" data-tabs="malware">
          <button role="tab" className="pill is-active" data-tab="0">Monitor</button>
          <button role="tab" className="pill" data-tab="1">Contain</button>
          <button role="tab" className="pill" data-tab="2">Block</button>
        </div>
        <div className="panels" data-panels="malware">
          <div className="panel is-active">
            <div className="panel__text">
              <h3>Around-the-clock registry watch</h3>
              <p>Watchtower analyzes new releases on npm, PyPI, RubyGems and Maven as they’re published. When a package turns malicious, you hear about it in minutes — with the list of repos that use it.</p>
            </div>
            <div className="panel__viz">
              <div className="alert-card"><span className="dot dot--red"></span><div><b>Malicious release published</b><small>color-parse-lite@2.8.0 · npm · 6 min ago</small></div></div>
              <div className="alert-card"><span className="dot dot--amber"></span><div><b>Exposure check running</b><small>Checking 318 repositories…</small></div></div>
              <div className="alert-card"><span className="dot dot--green"></span><div><b>2 services affected</b><small>Alert posted to #sec-oncall</small></div></div>
            </div>
          </div>
          <div className="panel">
            <div className="panel__text">
              <h3>Contain the blast radius</h3>
              <p>See every lockfile, branch and container image that pulled the bad version, plus a pinned upgrade PR ready to merge.</p>
            </div>
            <div className="panel__viz">
              <div className="alert-card"><span className="dot dot--amber"></span><div><b>billing-service</b><small>pnpm-lock.yaml · via ui-kit → color-parse-lite</small></div></div>
              <div className="alert-card"><span className="dot dot--amber"></span><div><b>marketing-site</b><small>package-lock.json · direct dependency</small></div></div>
              <div className="alert-card"><span className="dot dot--green"></span><div><b>Pin PR opened</b><small>color-parse-lite → 2.7.4</small></div></div>
            </div>
          </div>
          <div className="panel">
            <div className="panel__text">
              <h3>Block it before install</h3>
              <p>Policy gates in CI and the BugSentry CLI refuse known-bad packages before they reach a laptop or a build runner.</p>
            </div>
            <div className="panel__viz">
              <div className="alert-card"><span className="dot dot--red"></span><div><b>Install blocked</b><small>CI run #8812 · color-parse-lite@2.8.0</small></div></div>
              <div className="alert-card"><span className="dot dot--green"></span><div><b>Org policy active</b><small>Block mode on for npm, PyPI and Maven</small></div></div>
            </div>
          </div>
        </div>
      </div>
    </section>

    {/* AI lifecycle switch panel */}
    <section className="switch bg-grey">
      <div className="container">
        <h2 className="center">From first scan to final merge, AI does the busywork</h2>
        <div className="switch__wrap">
          <div className="switch__tabs" role="tablist" data-tabs="ai">
            <button role="tab" className="stab is-active" data-tab="0"><span>01</span>Find</button>
            <button role="tab" className="stab" data-tab="1"><span>02</span>Triage</button>
            <button role="tab" className="stab" data-tab="2"><span>03</span>Fix</button>
            <button role="tab" className="stab" data-tab="3"><span>04</span>Remember</button>
          </div>
          <div className="switch__panels" data-panels="ai">
            <div className="panel is-active">
              <div className="panel__text">
                <h3>Find the bugs patterns miss</h3>
                <p>Deterministic data-flow analysis traces untrusted input end to end. AI review then reads intent to flag broken authorization, race conditions and business-logic flaws.</p>
                <a href="#" className="link-arrow">How detection works <span>→</span></a>
              </div>
              <div className="mock"><div className="mock__row bad">refund.ts:33 · SQL injection</div><div className="mock__row bad">teams.go:120 · Missing tenant check</div><div className="mock__row">cart.py:58 · Double-spend race</div></div>
            </div>
            <div className="panel">
              <div className="panel__text">
                <h3>Triage in seconds, not sprints</h3>
                <p>Triage AI scores exploitability using reachability, exposure and your past decisions, so the queue starts with the five findings that matter today.</p>
                <a href="#" className="link-arrow">Meet Triage AI <span>→</span></a>
              </div>
              <div className="mock"><div className="mock__row">2,140 raw findings</div><div className="mock__row dim">− 1,902 unreachable or test-only</div><div className="mock__row bad">238 prioritized · 5 critical</div></div>
            </div>
            <div className="panel">
              <div className="panel__text">
                <h3>Fixes that pass review</h3>
                <p>Autopilot writes the patch, runs your tests, and comments in the PR with a one-line explanation. Developers merge; nobody files a ticket.</p>
                <a href="#" className="link-arrow">See Autopilot <span>→</span></a>
              </div>
              <div className="mock"><div className="mock__row">🛡️ bugsentry-bot reviewed PR #217</div><div className="mock__row ok">Suggested change · parameterize query · tests ✓</div><div className="mock__row dim">Commit suggestion · Dismiss</div></div>
            </div>
            <div className="panel">
              <div className="panel__text">
                <h3>Decide once, apply forever</h3>
                <p>Mark a pattern safe and say why. BugSentry stores that as a team rule and applies it to future scans across every repo.</p>
                <a href="#" className="link-arrow">Learn about team rules <span>→</span></a>
              </div>
              <div className="mock"><div className="mock__row ok">Rule saved: “fixtures/ uses fake credentials”</div><div className="mock__row dim">Auto-resolved 367 future findings</div></div>
            </div>
          </div>
        </div>
      </div>
    </section>

    {/* Integrations */}
    <section className="integrations">
      <div className="container two-col">
        <div>
          <p className="eyebrow">Integrations</p>
          <h2>Plugs into the tools you already ship with</h2>
          <p className="muted">Set up in about five minutes:</p>
          <ul className="checks">
            <li>Pull-request checks for GitHub, GitLab, Bitbucket and Azure DevOps</li>
            <li>IDE extensions for VS Code, JetBrains and Neovim</li>
            <li>CI templates for GitHub Actions, CircleCI, Jenkins and Buildkite</li>
            <li>Alerts to Slack, Microsoft Teams and PagerDuty</li>
            <li>Ticket sync with Jira and Linear</li>
            <li>MCP server so AI coding agents can scan before they commit</li>
          </ul>
          <a href="#" className="link-arrow">Browse all integrations <span>→</span></a>
        </div>
        <div className="orbit" aria-hidden="true">
          <div className="orbit__core"><img src="/assets/mark.svg" alt="" width="56" height="56" /></div>
          <span style={{'--a':'0deg'} as React.CSSProperties}>GitHub</span><span style={{'--a':'45deg'} as React.CSSProperties}>Slack</span><span style={{'--a':'90deg'} as React.CSSProperties}>VS Code</span><span style={{'--a':'135deg'} as React.CSSProperties}>Jira</span>
          <span style={{'--a':'180deg'} as React.CSSProperties}>Linear</span><span style={{'--a':'225deg'} as React.CSSProperties}>GitLab</span><span style={{'--a':'270deg'} as React.CSSProperties}>PagerDuty</span><span style={{'--a':'315deg'} as React.CSSProperties}>JetBrains</span>
        </div>
      </div>
    </section>

    {/* Roles */}
    <section className="roles">
      <div className="container">
        <p className="eyebrow center">One platform, three wins</p>
        <h2 className="center narrow">Developers ship faster, security sleeps better, leadership sees the numbers</h2>
        <div className="grid3">
          <article className="role reveal"><div className="role__icon">⌨️</div><h3>Developers</h3><ul><li>Findings inline in the PR and IDE</li><li>One-click fixes with clear explanations</li><li>No context switching to another dashboard</li></ul></article>
          <article className="role reveal"><div className="role__icon">🛡️</div><h3>Security teams</h3><ul><li>Code, deps and secrets in one queue</li><li>Custom rules in plain YAML</li><li>Org-wide policies with audit history</li></ul></article>
          <article className="role reveal"><div className="role__icon">📈</div><h3>Engineering leaders</h3><ul><li>Mean-time-to-fix by team and repo</li><li>Audit-ready reports for SOC 2 and ISO</li><li>Risk trends you can show the board</li></ul></article>
        </div>
      </div>
    </section>

    {/* Results + testimonials */}
    <section className="results bg-tint">
      <div className="container">
        <h2 className="center big">Less noise.<br />More fixed.</h2>
        <div className="stats">
          <div className="stat"><b data-count="85" data-suffix="%">0</b><span>fewer alerts after<br />reachability filtering</span></div>
          <div className="stat"><b data-count="4.2" data-suffix="x">0</b><span>faster mean time to fix</span></div>
          <div className="stat"><b data-count="71" data-suffix="%">0</b><span>of Autopilot fixes merged unchanged</span></div>
        </div>

        <div className="carousel" id="carousel">
          <div className="carousel__viewport"><div className="carousel__track">
            <figure className="quote">
              <blockquote>“We went from a 3,000-item backlog nobody trusted to a short list our engineers actually clear every sprint. BugSentry made security feel like part of code review instead of a separate chore.”</blockquote>
              <figcaption><img className="avatar" src="/assets/people/maya.svg" alt="" /><div><b>Maya Okafor</b><small>Head of Platform Security · Northwind</small></div></figcaption>
            </figure>
            <figure className="quote">
              <blockquote>“Autopilot’s fixes read like a senior engineer wrote them. Most of the time our developers just hit merge.”</blockquote>
              <figcaption><img className="avatar" src="/assets/people/daniel.svg" alt="" /><div><b>Daniel Reyes</b><small>Staff Engineer · OrbitPay</small></div></figcaption>
            </figure>
            <figure className="quote">
              <blockquote>“Watchtower flagged a compromised package eleven minutes after it was published. We had it pinned across every service before lunch.”</blockquote>
              <figcaption><img className="avatar" src="/assets/people/priya.svg" alt="" /><div><b>Priya Nair</b><small>AppSec Lead · Helixa</small></div></figcaption>
            </figure>
          </div></div>
          <div className="carousel__nav">
            <button className="logo-btn is-active" data-slide="0"><img src="/assets/customers/northwind.svg" alt="Northwind" /></button>
            <button className="logo-btn" data-slide="1"><img src="/assets/customers/orbitpay.svg" alt="OrbitPay" /></button>
            <button className="logo-btn" data-slide="2"><img src="/assets/customers/helixa.svg" alt="Helixa" /></button>
          </div>
        </div>
        <p className="center"><a href="#" className="link-arrow">How we measure these numbers <span>→</span></a></p>
      </div>
    </section>

    {/* Demo form */}
    <section className="demo bg-tint" id="contact">
      <div className="container two-col">
        <div>
          <h2 className="big">See BugSentry on your own code</h2>
          <p className="muted demo__lead">Connect a repo and we’ll walk you through real findings in a 30-minute session. No slides.</p>
          <ul className="checks">
            <li>Free for open-source and teams up to 10 developers</li>
            <li>SOC 2 Type II · code never leaves your CI if you prefer</li>
          </ul>
        </div>
        <form className="demo-form" data-form="demo">
          <div className="row2">
            <label>First name<input name="first" required /></label>
            <label>Last name<input name="last" required /></label>
          </div>
          <label>Work email<input type="email" name="email" required /></label>
          <label>Company<input name="company" required /></label>
          <label>Team size
            <select name="size">
              <option>1–10 developers</option><option>11–50 developers</option><option>51–250 developers</option><option>250+ developers</option>
            </select>
          </label>
          <label>Most interested in
            <select name="interest">
              <option>The full platform</option><option>BugSentry Scan</option><option>BugSentry Deps</option>
              <option>BugSentry Secrets</option><option>Autopilot</option><option>Watchtower</option>
            </select>
          </label>
          <label className="check"><input type="checkbox" name="optin" /> Send me product updates (about once a month)</label>
          <button className="btn btn--primary btn--block" type="submit">Book my demo</button>
          <p className="form-note">We’ll only use your details to arrange the demo. <a href="#">Privacy policy</a></p>
        </form>
      </div>
    </section>
  </main>

  <footer className="footer">
    <div className="container">
      <div className="footer__grid">
        <div className="footer__brand">
          <a href="#" className="logo logo--light"><img src="/assets/logo-light.svg" alt="BugSentry" width="168" height="32" /></a>
          <p>Catch the bug before it ships.</p>
        </div>
        <div><h6>Platform</h6><a href="#">BugSentry Scan</a><a href="#">BugSentry Deps</a><a href="#">BugSentry Secrets</a><a href="#">Autopilot</a><a href="#">Triage AI</a><a href="#">Watchtower</a></div>
        <div><h6>Use cases</h6><a href="#">AI-generated code</a><a href="#">Supply chain defense</a><a href="#">Compliance</a><a href="#">Platform teams</a><a href="#">Startups</a></div>
        <div><h6>Developers</h6><a href="#">Documentation</a><a href="#">CLI reference</a><a href="#">API</a><a href="/rules">Rule library</a><a href="/playground">Sandbox</a><a href="#">Changelog</a><a href="#">Status</a></div>
        <div><h6>Company</h6><a href="#">About us</a><a href="#">Careers</a><a href="#">Trust center</a><a href="#contact">Contact</a></div>
        <div className="footer__news">
          <h6>The Patch Notes</h6>
          <p>A monthly digest of new vulnerabilities and what to do about them.</p>
          <form className="email-pill email-pill--dark" data-form="newsletter">
            <input type="email" placeholder="you@company.com" aria-label="Email for newsletter" required />
            <button className="btn btn--primary btn--sm" type="submit">Subscribe</button>
          </form>
          <div className="socials">
            <a href="#" aria-label="X">𝕏</a><a href="#" aria-label="GitHub">gh</a><a href="#" aria-label="LinkedIn">in</a><a href="#" aria-label="YouTube">▶</a><a href="#" aria-label="Discord">dc</a>
          </div>
        </div>
      </div>
      <div className="footer__bottom">
        <span>© 2026 BugSentry. All rights reserved.</span>
        <span><a href="#">Terms</a> · <a href="#">Privacy</a> · <a href="#">Security</a></span>
      </div>
    </div>
  </footer>

  <button className="cookie" aria-label="Cookie preferences" title="Cookie preferences">🍪</button>
  <div className="toast" id="toast" role="status"></div>

  
      <MarketingEffects />
    </>
  );
}
