require "json"

class CaskModel
  attr_reader :result

  def initialize(token)
    @result = {token: token, dependencies: [], apps: [], uninstall: [], postflight: []}
  end

  def version(value = nil)
    @result[:version] = value unless value.nil?
    @result.fetch(:version)
  end

  [:sha256, :url, :name, :desc, :homepage].each do |field|
    define_method(field) { |value| @result[field] = value }
  end

  def depends_on(**values)
    @result[:dependencies] << values.transform_values do |value|
      value.is_a?(Symbol) ? {symbol: value.to_s} : value
    end
  end

  def app(path)
    @result[:apps] << path
  end

  def uninstall(**options)
    @result[:uninstall] << options
  end

  def caveats(text)
    @result[:caveats] = text
  end

  def appdir
    "/Applications"
  end

  def postflight(&block)
    instance_eval(&block)
  end

  def system_command(command, **options)
    @result[:postflight] << options.merge(command: command)
  end
end

def cask(token, &block)
  model = CaskModel.new(token)
  model.instance_eval(&block)
  puts JSON.generate(model.result)
end

eval(STDIN.read, binding, "daddy-menu.rb")
