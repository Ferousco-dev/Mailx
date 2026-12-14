import Link from "../components/Link";
import { Page } from "./Pages";

/**
 * The blog. Posts are plain components in this file, newest first, so a post
 * is one pull request and is pre-rendered like the other public pages.
 * Every statement in a post must match the code.
 */

type Post = { slug: string; title: string; date: string; lead: string; body: () => JSX.Element };

export const POSTS: Post[] = [
  {
    slug: "no-sdk-needed",
    title: "You don't need an SDK to send with MailX",
    date: "14 December 2026",
    lead: "The API is one HTTPS request with JSON. Here is what that means for your language.",
    body: () => (
      <>
        <p>
          People ask which SDK to install. You don't need one. Sending an email is a single <code>POST</code> to{" "}
          <code>/v1/emails</code> with a JSON body and your key in the <code>Authorization</code> header. Every language
          ships an HTTP client that can do that.
        </p>
        <h2>What the request looks like</h2>
        <p>
          Put your key in <code>MAILX_API_KEY</code> and send <code>from</code>, <code>to</code>, <code>subject</code> and{" "}
          <code>text</code> or <code>html</code>. A <code>202</code> means MailX has the email and will deliver it. The
          home page shows the same request in cURL, Node.js, Python, Go, PHP, Ruby, Java and C#, using only what comes
          with each language.
        </p>
        <h2>What an SDK would add</h2>
        <p>
          Mostly types and retries. You can get the retry part today: send an <code>Idempotency-Key</code> header and
          repeat the request if your connection drops. For 24 hours, a repeat with the same key gets the first answer back and sends nothing new.
        </p>
        <h2>Everything else is the same API</h2>
        <p>
          Domains, keys, webhooks, topics and logs all live under <code>/v1</code> and work the same way. The{" "}
          <a href="/docs" target="_blank" rel="noopener noreferrer">API reference</a> lists every route, and the{" "}
          <Link to="/guide">guide</Link> walks you through your first email. If a typed client for your language would
          help, <a href="https://github.com/Ferousco-dev/Mailx/issues" target="_blank" rel="noopener noreferrer">open an issue</a> and
          tell us which one.
        </p>
      </>
    ),
  },
];

export function BlogIndex() {
  return (
    <Page kicker="Blog" title="Notes from MailX" intro={<p>What we're building and how to use it.</p>}>
      <ul className="lp-posts">
        {POSTS.map((p) => (
          <li key={p.slug}>
            <Link to={`/blog/${p.slug}`}>
              <span className="lp-updated">{p.date}</span>
              <b>{p.title}</b>
              <span>{p.lead}</span>
            </Link>
          </li>
        ))}
      </ul>
    </Page>
  );
}

export function BlogPost({ slug }: { slug: string }) {
  const post = POSTS.find((p) => p.slug === slug);
  if (!post) {
    return (
      <Page kicker="Blog" title="Post not found" intro={<p>It may have moved. <Link to="/blog">See all posts</Link>.</p>}>
        {null}
      </Page>
    );
  }
  return (
    <Page kicker="Blog" title={post.title} intro={<p className="lp-updated">{post.date}</p>}>
      {post.body()}
      <p><Link to="/blog">All posts</Link></p>
    </Page>
  );
}

export function Blog({ path }: { path: string }) {
  return path === "/blog" || path === "/blog/" ? <BlogIndex /> : <BlogPost slug={path.replace(/^\/blog\//, "").replace(/\/$/, "")} />;
}
