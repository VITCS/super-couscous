// Package samples holds a deliberately vulnerable demo repository so new
// users can see BugSentry working without uploading their own code.
package samples

import "github.com/VITCS/super-couscous/backend/internal/engine"

// DemoRepo returns the "acme-shop" sample project.
func DemoRepo() []engine.File {
	return []engine.File{
		{Path: "README.md", Content: "# acme-shop\n\nA small storefront used to demo BugSentry. It contains intentional security bugs.\n"},
		{Path: "package.json", Content: `{
  "name": "acme-shop",
  "version": "1.4.0",
  "dependencies": {
    "express": "4.18.2",
    "lodash": "^4.17.15",
    "jsonwebtoken": "8.5.1",
    "minimist": "1.2.5",
    "pg": "8.11.3"
  },
  "devDependencies": {
    "event-stream": "3.3.6",
    "jest": "29.7.0"
  }
}
`},
		{Path: "services/checkout/refund.ts", Content: `import { Request, Response } from "express";
import { db } from "../../lib/db";

export async function refund(req: Request, res: Response) {
  const { orderId, amount } = req.body;
  await db.query(` + "`UPDATE orders SET refunded=${amount} WHERE id=${orderId}`" + `);
  res.json({ ok: true });
}
`},
		{Path: "services/auth/session.js", Content: `const jwt = require("jsonwebtoken");
const crypto = require("crypto");
const _ = require("lodash");

function currentUser(req) {
  // decode() does not verify the signature
  return jwt.decode(req.headers.authorization);
}

function resetToken() {
  const resetToken = Math.random().toString(36).slice(2);
  return resetToken;
}

function hashPassword(pw) {
  return crypto.createHash("md5").update(pw).digest("hex");
}

module.exports = { currentUser, resetToken, hashPassword, pick: _.pick };
`},
		{Path: "services/web/server.js", Content: `const express = require("express");
const { exec } = require("child_process");
const app = express();

app.get("/hello", (req, res) => {
  res.send(req.query.name);
});

app.get("/go", (req, res) => {
  res.redirect(req.query.next);
});

app.post("/admin/backup", (req, res) => {
  exec(` + "`tar -czf /backups/${req.body.name}.tgz /data`" + `, () => res.sendStatus(204));
});

const STRIPE_KEY = "` + fakeStripeKey + `";
app.listen(3000);
`},
		{Path: "web/src/profile.js", Content: `export function renderBio(user) {
  const el = document.getElementById("bio");
  el.innerHTML = user.bio;
  el.innerHTML = "<em>loading</em>";
}
`},
		{Path: "analytics/requirements.txt", Content: "flask==2.2.2\nrequests==2.28.1\npyyaml==5.3\njinja2==3.1.4\n"},
		{Path: "analytics/app.py", Content: `import sqlite3
import subprocess
import hashlib
import yaml
import requests
from flask import Flask, request

app = Flask(__name__)
db = sqlite3.connect("analytics.db", check_same_thread=False)

@app.route("/report")
def report():
    cur = db.cursor()
    cur.execute(f"SELECT * FROM events WHERE user = '{request.args['user']}'")
    return {"rows": cur.fetchall()}

@app.route("/config", methods=["POST"])
def load_config():
    cfg = yaml.load(request.data)
    return cfg

@app.route("/ping")
def ping():
    host = request.args.get("host")
    return subprocess.check_output(f"ping -c 1 {host}", shell=True)

def fingerprint(email):
    return hashlib.md5(email.encode()).hexdigest()

def fetch_partner():
    return requests.get("https://partner.internal/api", verify=False)

if __name__ == "__main__":
    app.run(host="0.0.0.0", debug=True)
`},
		{Path: "analytics/tests/test_app.py", Content: `import hashlib

def test_fingerprint():
    assert hashlib.md5(b"a@b.c").hexdigest()
`},
		{Path: "billing/go.mod", Content: "module acme/billing\n\ngo 1.22\n\nrequire (\n\tgithub.com/dgrijalva/jwt-go v3.2.0+incompatible\n\tgolang.org/x/net v0.10.0\n)\n"},
		{Path: "billing/invoices.go", Content: `package billing

import (
	"crypto/tls"
	"database/sql"
	"fmt"
	"net/http"

	_ "github.com/dgrijalva/jwt-go"
)

func GetInvoice(db *sql.DB, id string) (*sql.Rows, error) {
	return db.Query(fmt.Sprintf("SELECT * FROM invoices WHERE id = '%s'", id))
}

func Client() *http.Client {
	return &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
}
`},
		{Path: "deploy/.env.example", Content: "DATABASE_URL=postgres://localhost/acme\nAWS_ACCESS_KEY_ID=AKIAQ3EGUZ7LJ4MXRV2T\n"},
	}
}

// fakeStripeKey is a made-up key for the demo. It is assembled at runtime so
// the literal never appears in source (keeps secret scanners on the repo quiet).
var fakeStripeKey = "sk_" + "live_" + "51HxQe2Lk9vRtYpZmNaBcDeFgH7"
