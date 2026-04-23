package facebook

import "fmt"

func contentExtractionJS(limitComments int) string {
	return fmt.Sprintf(`JSON.stringify((() => {
  const text = (el) => (el && el.textContent ? el.textContent.replace(/\s+/g, ' ').trim() : '');
  const attr = (sel, name) => {
    const el = document.querySelector(sel);
    return el ? (el.getAttribute(name) || '') : '';
  };
  const canonical = attr('link[rel="canonical"]', 'href') || location.href;
  const contentType = canonical.includes('/reel/') || canonical.includes('watch') ? 'reel' : (canonical.includes('/posts/') || canonical.includes('story.php') ? 'post' : 'unknown');
  const media = [];
  const seen = new Set();

  const pushMedia = (type, url, width, height, quality) => {
    if (!url || seen.has(url)) return;
    seen.add(url);
    media.push({ type, url, width: width || 0, height: height || 0, quality: quality || '' });
  };

  document.querySelectorAll('video').forEach((video) => {
    pushMedia('video', video.currentSrc || video.src || '', video.videoWidth || 0, video.videoHeight || 0, 'visible');
  });
  document.querySelectorAll('source').forEach((source) => {
    pushMedia('video', source.src || '', 0, 0, 'source');
  });
  document.querySelectorAll('img').forEach((img) => {
    const src = img.currentSrc || img.src || '';
    if (src.includes('scontent') || src.includes('fbcdn')) {
      pushMedia('image', src, img.naturalWidth || 0, img.naturalHeight || 0, 'visible');
    }
  });
  pushMedia('video', attr('meta[property="og:video"]', 'content'), 0, 0, 'og');
  pushMedia('image', attr('meta[property="og:image"]', 'content'), 0, 0, 'og');

  const comments = [];
  const commentSeen = new Set();
  const candidateSelectors = [
    '[aria-label*="Comment"] [dir="auto"]',
    'div[role="article"] ul li [dir="auto"]',
    'div[role="article"] [data-ad-preview="message"]'
  ];
  for (const selector of candidateSelectors) {
    document.querySelectorAll(selector).forEach((node) => {
      const value = text(node);
      if (!value || value.length < 3 || commentSeen.has(value)) return;
      commentSeen.add(value);
      comments.push({ author: '', text: value, timestamp: '' });
    });
    if (comments.length >= %d) break;
  }

  const author = text(document.querySelector('h1')) ||
    attr('meta[property="og:title"]', 'content') ||
    (document.title || '').replace(/\s+\|\s+Facebook.*$/, '').trim();

  const caption = attr('meta[property="og:description"]', 'content') ||
    attr('meta[name="description"]', 'content') ||
    text(document.querySelector('[data-ad-preview="message"]')) ||
    text(document.querySelector('div[role="article"] [dir="auto"]'));

  const createdAt = attr('meta[property="article:published_time"]', 'content') ||
    attr('time', 'datetime');

  const idMatch = canonical.match(/(\d{5,})/);
  return {
    resolvedUrl: canonical,
    contentType,
    facebookId: idMatch ? idMatch[1] : '',
    author,
    caption,
    createdAt,
    media,
    comments: comments.slice(0, %d)
  };
})())`, limitComments, limitComments)
}

func profileExtractionJS(limitPosts, limitComments int) string {
	return fmt.Sprintf(`JSON.stringify((() => {
  const text = (el) => (el && el.textContent ? el.textContent.replace(/\s+/g, ' ').trim() : '');
  const attr = (el, name) => (el ? (el.getAttribute(name) || '') : '');
  const attrQ = (sel, name) => {
    const el = document.querySelector(sel);
    return attr(el, name);
  };
  const firstText = (selectors) => {
    for (const selector of selectors) {
      const el = document.querySelector(selector);
      const value = text(el);
      if (value) return value;
    }
    return '';
  };
  const countersText = document.body ? document.body.innerText : '';
  const followers = (countersText.match(/([\d.,KMB]+\s+followers)/i) || [])[1] || '';
  const friends = (countersText.match(/([\d.,KMB]+\s+friends)/i) || [])[1] || '';
  const profile = {
    displayName: firstText(['h1', '[role="main"] h2']),
    username: location.pathname.replace(/^\/+|\/+$/g, ''),
    profileUrl: attrQ('link[rel="canonical"]', 'href') || location.href,
    bio: attrQ('meta[name="description"]', 'content') || firstText(['[data-ad-preview="message"]', '[role="main"] [dir="auto"]']),
    avatarUrl: attrQ('meta[property="og:image"]', 'content'),
    followers,
    friends,
    verified: !!document.querySelector('[aria-label*="Verified"], svg[aria-label*="Verified"]')
  };

  const posts = [];
  const seen = new Set();
  document.querySelectorAll('div[role="article"]').forEach((article) => {
    if (posts.length >= %d) return;

    const caption = firstTextFrom(article, ['[data-ad-preview="message"]', '[dir="auto"]']);
    const links = Array.from(article.querySelectorAll('a[href]')).map((a) => a.href).filter(Boolean);
    const resolvedUrl = links.find((href) => href.includes('/posts/') || href.includes('/reel/') || href.includes('story.php')) || '';
    const match = resolvedUrl.match(/(\d{5,})/);
    const key = resolvedUrl || caption;
    if (!key || seen.has(key)) return;
    seen.add(key);

    const media = [];
    const mediaSeen = new Set();
    article.querySelectorAll('video').forEach((video) => {
      const src = video.currentSrc || video.src || '';
      if (!src || mediaSeen.has(src)) return;
      mediaSeen.add(src);
      media.push({ type: 'video', url: src, width: video.videoWidth || 0, height: video.videoHeight || 0, quality: 'visible' });
    });
    article.querySelectorAll('img').forEach((img) => {
      const src = img.currentSrc || img.src || '';
      if (!(src.includes('scontent') || src.includes('fbcdn')) || mediaSeen.has(src)) return;
      mediaSeen.add(src);
      media.push({ type: 'image', url: src, width: img.naturalWidth || 0, height: img.naturalHeight || 0, quality: 'visible' });
    });

    const comments = [];
    const commentSeen = new Set();
    article.querySelectorAll('[aria-label*="Comment"] [dir="auto"], ul li [dir="auto"]').forEach((node) => {
      const value = text(node);
      if (!value || value.length < 3 || commentSeen.has(value) || comments.length >= %d) return;
      commentSeen.add(value);
      comments.push({ author: '', text: value, timestamp: '' });
    });

    posts.push({
      resolvedUrl,
      contentType: resolvedUrl.includes('/reel/') ? 'reel' : 'post',
      facebookId: match ? match[1] : '',
      author: profile.displayName,
      caption,
      createdAt: attr(article.querySelector('time'), 'datetime'),
      media,
      comments
    });
  });

  function firstTextFrom(root, selectors) {
    for (const selector of selectors) {
      const el = root.querySelector(selector);
      const value = text(el);
      if (value) return value;
    }
    return '';
  }

  return { profile, posts };
})())`, limitPosts, limitComments)
}

func resourceEntriesJS() string {
	return `JSON.stringify((performance.getEntriesByType('resource') || []).map((entry) => ({
  name: entry.name,
  initiatorType: entry.initiatorType || '',
  duration: entry.duration || 0
})))`
}
