Gem::Specification.new do |spec|
  spec.name          = "loupe-rails"
  spec.version       = "0.1.0"
  spec.authors       = ["Loupe Contributors"]
  spec.summary       = "Zero-config Loupe visual testing manifest adapter for Ruby on Rails"
  spec.license       = "MIT"
  spec.required_ruby_version = ">= 3.1"

  spec.files = Dir["lib/**/*", "README.md"]
  spec.add_dependency "railties", ">= 7.0"
end
