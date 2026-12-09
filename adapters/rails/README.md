# Loupe Ruby on Rails Adapter (`loupe-rails`)

Zero-config `/_loupe/manifest.json` engine for **Ruby on Rails 7 / 8**.

## Install

In `Gemfile`:

```ruby
group :development, :test do
  gem "loupe-rails"
end
```

## Setup (1 line)

In `config/routes.rb`:

```ruby
mount Loupe::Rails::Engine => "/_loupe"
```

Automatically returns `404` in production (`Rails.env.development? || Rails.env.test?`). Discovers static GET routes and hashes controller files for `loupe check --affected`.

```bash
loupe check --url http://127.0.0.1:3000 --all --dark --mobile
```
