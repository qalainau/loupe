Gem::Specification.new do |spec|
  spec.name          = "loupe-rails"
  spec.version       = "0.1.0"
  spec.authors       = ["Loupe Contributors"]
  spec.summary       = "Zero-config Loupe visual testing manifest adapter for Ruby on Rails"
  spec.homepage      = "https://warpui.com/loupe"
  spec.license       = "MIT"
  spec.required_ruby_version = ">= 3.1"

  spec.metadata["homepage_uri"] = spec.homepage
  spec.metadata["source_code_uri"] = "https://github.com/qalainau/loupe/tree/main/adapters/rails"

  spec.files = Dir["lib/**/*", "README.md"]
  spec.add_dependency "railties", ">= 7.0"
end
